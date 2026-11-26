package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func writeAgentFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(dir, 0o755))
	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	return path
}

func TestParseAgentFile(t *testing.T) {
	t.Parallel()

	t.Run("a pinned model", func(t *testing.T) {
		t.Parallel()
		path := writeAgentFile(t, t.TempDir(), "terraform.md", `---
name: terraform
description: >
  Use for Terraform provider
  and HCL questions.
model: copilot/gpt-6.1-sol
reasoning_effort: high
tools: [view, grep, bash]
---

You are a Terraform specialist.
`)
		agent, err := ParseAgentFile(path)
		require.NoError(t, err)
		require.Equal(t, "terraform", agent.ID)
		require.Equal(t, "Use for Terraform provider and HCL questions.", agent.Description, "a folded description is one line")
		require.Equal(t, &SelectedModel{Provider: "copilot", Model: "gpt-6.1-sol", ReasoningEffort: "high"}, agent.SelectedModel)
		require.Nil(t, agent.AllowedTools, "a tools field is ignored: tools come from the launching agent")
		require.Nil(t, agent.AllowedMCP)
		require.Equal(t, "You are a Terraform specialist.", agent.Prompt)
		require.Equal(t, path, agent.Path)
		require.True(t, agent.IsCustom())
	})

	t.Run("the name defaults to the file name and the model to the large slot", func(t *testing.T) {
		t.Parallel()
		path := writeAgentFile(t, t.TempDir(), "api-review.md", "---\ndescription: Reviews APIs.\n---\nReview the API.\n")
		agent, err := ParseAgentFile(path)
		require.NoError(t, err)
		require.Equal(t, "api-review", agent.ID)
		require.Equal(t, SelectedModelTypeLarge, agent.Model)
		require.Nil(t, agent.SelectedModel)
	})

	t.Run("a model ID may contain slashes", func(t *testing.T) {
		t.Parallel()
		path := writeAgentFile(t, t.TempDir(), "router.md", "---\ndescription: d\nmodel: openrouter/anthropic/claude\n---\nbody\n")
		agent, err := ParseAgentFile(path)
		require.NoError(t, err)
		require.Equal(t, &SelectedModel{Provider: "openrouter", Model: "anthropic/claude"}, agent.SelectedModel)
	})

	t.Run("the small slot", func(t *testing.T) {
		t.Parallel()
		path := writeAgentFile(t, t.TempDir(), "quick.md", "---\ndescription: d\nmodel: small\n---\nbody\n")
		agent, err := ParseAgentFile(path)
		require.NoError(t, err)
		require.Equal(t, SelectedModelTypeSmall, agent.Model)
		require.Nil(t, agent.SelectedModel)
	})

	for name, tc := range map[string]struct{ file, content, wantErr string }{
		"no front matter":         {"a.md", "Just a prompt.\n", "no YAML frontmatter"},
		"no description":          {"a.md", "---\nname: a\n---\nbody\n", "description is required"},
		"no prompt":               {"a.md", "---\ndescription: d\n---\n\n", "no prompt"},
		"a built-in name":         {"task.md", "---\ndescription: d\n---\nbody\n", "reserved"},
		"a name with spaces":      {"a.md", "---\nname: my agent\ndescription: d\n---\nbody\n", "alphanumeric"},
		"a model with no slash":   {"a.md", "---\ndescription: d\nmodel: gpt-6\n---\nbody\n", `must be "provider/model"`},
		"an effort with no model": {"a.md", "---\ndescription: d\nreasoning_effort: high\n---\nbody\n", "reasoning_effort needs"},
	} {
		t.Run("rejects "+name, func(t *testing.T) {
			t.Parallel()
			_, err := ParseAgentFile(writeAgentFile(t, t.TempDir(), tc.file, tc.content))
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestAddCustomAgents(t *testing.T) {
	t.Parallel()

	global := t.TempDir()
	project := t.TempDir()
	writeAgentFile(t, global, "terraform.md", "---\ndescription: The global one.\n---\nglobal\n")
	writeAgentFile(t, global, "docs.md", "---\ndescription: Writes docs.\n---\ndocs\n")
	writeAgentFile(t, project, "terraform.md", "---\ndescription: The project one.\n---\nproject\n")
	writeAgentFile(t, project, "broken.md", "no front matter here\n")
	writeAgentFile(t, project, "notes.txt", "---\ndescription: Not an agent file.\n---\nbody\n")

	cfg := &Config{Options: &Options{}}
	cfg.SetupAgents()
	cfg.addCustomAgents([]string{global, filepath.Join(t.TempDir(), "missing"), project})

	custom := cfg.CustomAgents()
	require.Len(t, custom, 2, "the broken file and the non-markdown file are skipped")
	require.Equal(t, "docs", custom[0].ID)
	require.Equal(t, "terraform", custom[1].ID)

	require.Equal(t, "The project one.", custom[1].Description, "a later directory replaces an earlier one")

	require.Contains(t, cfg.Agents, AgentCoder, "the built-in agents are kept")
	require.False(t, cfg.Agents[AgentCoder].IsCustom())
}

// A sub-agent follows the mode of the agent that launches it: it gets
// that agent's tools and MCP servers, minus the ones no sub-agent has.
func TestAgentWithToolsOf(t *testing.T) {
	t.Parallel()

	cfg := &Config{Options: &Options{DisabledTools: []string{"download"}}}
	cfg.SetupAgents()
	custom := Agent{ID: "terraform", Path: "/agents/terraform.md"}

	underCoder := custom.WithToolsOf(cfg.Agents[AgentCoder])
	require.Contains(t, underCoder.AllowedTools, "bash")
	require.Contains(t, underCoder.AllowedTools, "edit")
	require.Contains(t, underCoder.AllowedTools, "view")
	require.NotContains(t, underCoder.AllowedTools, "download", "a disabled tool stays disabled")
	for _, tool := range []string{"agent", "agentic_fetch", "question", "session_title"} {
		require.NotContains(t, underCoder.AllowedTools, tool)
	}
	require.Nil(t, underCoder.AllowedMCP, "the coder has every MCP server, so the sub-agent does too")

	underPlan := custom.WithToolsOf(cfg.Agents[AgentPlan])
	require.ElementsMatch(t, cfg.Agents[AgentTask].AllowedTools, underPlan.AllowedTools, "read-only under the plan agent")
	require.NotNil(t, underPlan.AllowedMCP)
	require.Empty(t, underPlan.AllowedMCP, "the plan agent has no MCP servers")

	require.Nil(t, custom.AllowedTools, "the agent itself is left as it was")
	require.Contains(t, cfg.Agents[AgentCoder].AllowedTools, "agent", "and so is the parent")
}

func TestAgentDirs(t *testing.T) {
	globalDir := t.TempDir()
	t.Setenv("CRUSH_GLOBAL_CONFIG", globalDir)

	workingDir := t.TempDir()
	dirs := AgentDirs(workingDir)
	require.Equal(t, filepath.Join(globalDir, "agents"), dirs[0], "the user's agents come first, so a project can replace them")
	require.Equal(t, filepath.Join(workingDir, ".crush", "agents"), dirs[len(dirs)-1])

	require.Equal(t, []string{filepath.Join(globalDir, "agents")}, AgentDirs(""))
}
