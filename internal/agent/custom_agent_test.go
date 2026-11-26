package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/agent/tools"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/hooks"
	"github.com/charmbracelet/crush/internal/permission"
	"github.com/charmbracelet/crush/internal/usage"
	"github.com/stretchr/testify/require"
)

// customAgentRequest is what the fake provider saw of one request.
type customAgentRequest struct {
	Model  string
	System string
	Tools  []string
}

// customAgentEnv is a coordinator wired to a fake provider that offers a
// cheap main model and an expensive domain model, with agent files in the
// project's .crush/agents directory.
type customAgentEnv struct {
	fakeEnv
	coord    *coordinator
	cfg      *config.ConfigStore
	requests func() []customAgentRequest
	usage    *fakeUsageRecorder
}

// turnUsage returns the ledger entries of the sub-agents' own turns. The
// title generated for each new session is recorded too, on its own
// goroutine, so it is left out.
func (e customAgentEnv) turnUsage() []usage.Event {
	e.usage.mu.Lock()
	defer e.usage.mu.Unlock()
	var turns []usage.Event
	for _, ev := range e.usage.events {
		if ev.Source == usage.SourceTurn {
			turns = append(turns, ev)
		}
	}
	return turns
}

func newCustomAgentEnv(t *testing.T, agentFiles map[string]string) customAgentEnv {
	t.Helper()
	const chunk = `{"id":"c","object":"chat.completion.chunk","created":0,"model":"m","choices":[{"index":0,"delta":%s,"finish_reason":%s}]%s}`

	var (
		mu   sync.Mutex
		seen []customAgentRequest
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
			Tools []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
		}
		_ = json.Unmarshal(body, &req)
		// Title generation runs on its own goroutine; only the agents'
		// own requests are recorded.
		if !strings.Contains(string(body), "Generate a concise title") {
			rec := customAgentRequest{Model: req.Model}
			for _, m := range req.Messages {
				if m.Role == "system" {
					rec.System += fmt.Sprint(m.Content)
				}
			}
			for _, tool := range req.Tools {
				rec.Tools = append(rec.Tools, tool.Function.Name)
			}
			mu.Lock()
			seen = append(seen, rec)
			mu.Unlock()
		}
		w.Header().Set("Content-Type", "text/event-stream")
		// The tool-calling model asks for one tool call, then answers
		// with whatever the tool call came back with.
		if req.Model == "tool-model" {
			var toolResult string
			for _, m := range req.Messages {
				if m.Role == "tool" {
					toolResult = fmt.Sprint(m.Content)
				}
			}
			if toolResult == "" {
				call := `{"role":"assistant","tool_calls":[{"index":0,"id":"inner-call","type":"function","function":{"name":"glob","arguments":"{\"pattern\":\"*.tf\"}"}}]}`
				fmt.Fprintf(w, "data: "+chunk+"\n\n", call, "null", "")
				fmt.Fprintf(w, "data: "+chunk+"\n\n", `{}`, `"tool_calls"`, "")
				fmt.Fprint(w, "data: [DONE]\n\n")
				return
			}
			quoted, _ := json.Marshal("tool said: " + toolResult)
			fmt.Fprintf(w, "data: "+chunk+"\n\n", `{"role":"assistant","content":`+string(quoted)+`}`, "null", "")
			fmt.Fprintf(w, "data: "+chunk+"\n\n", `{}`, `"stop"`, "")
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		fmt.Fprintf(w, "data: "+chunk+"\n\n", `{"role":"assistant","content":"answer from `+req.Model+`"}`, "null", "")
		fmt.Fprintf(w, "data: "+chunk+"\n\n", `{}`, `"stop"`, `,"usage":{"prompt_tokens":1000,"completion_tokens":10,"total_tokens":1010}`)
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)

	// Keep the user's own config and agent files out of the test.
	t.Setenv("CRUSH_GLOBAL_CONFIG", t.TempDir())
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())

	env := testEnv(t)
	crushJSON := fmt.Sprintf(`{
  "options": {"disable_default_providers": true, "disable_provider_auto_update": true},
  "providers": {"mock": {"id": "mock", "name": "Mock", "type": "openai-compat",
    "base_url": %q, "api_key": "key",
    "models": [
      {"id": "main-model", "name": "Main", "context_window": 8192, "default_max_tokens": 128, "cost_per_1m_in": 1},
      {"id": "domain-model", "name": "Domain", "context_window": 8192, "default_max_tokens": 128, "cost_per_1m_in": 100},
      {"id": "tool-model", "name": "Tool", "context_window": 8192, "default_max_tokens": 128}
    ]}},
  "models": {"large": {"provider": "mock", "model": "main-model"},
             "small": {"provider": "mock", "model": "main-model"}}
}`, srv.URL)
	require.NoError(t, os.WriteFile(filepath.Join(env.workingDir, "crush.json"), []byte(crushJSON), 0o644))
	agentsDir := filepath.Join(env.workingDir, ".crush", "agents")
	require.NoError(t, os.MkdirAll(agentsDir, 0o755))
	for name, content := range agentFiles {
		require.NoError(t, os.WriteFile(filepath.Join(agentsDir, name), []byte(content), 0o644))
	}

	cfg, err := config.Init(t.Context(), env.workingDir, "", false)
	require.NoError(t, err)

	recorder := &fakeUsageRecorder{}
	return customAgentEnv{
		fakeEnv: env,
		cfg:     cfg,
		usage:   recorder,
		coord: &coordinator{
			cfg:         cfg,
			sessions:    env.sessions,
			messages:    env.messages,
			permissions: env.permissions,
			history:     env.history,
			filetracker: *env.filetracker,
			usage:       recorder,
		},
		requests: func() []customAgentRequest {
			mu.Lock()
			defer mu.Unlock()
			return append([]customAgentRequest(nil), seen...)
		},
	}
}

// callAgentTool runs the agent tool the way the caller's turn would.
func (e customAgentEnv) callAgentTool(t *testing.T, caller, input string) fantasy.ToolResponse {
	t.Helper()
	resp, _ := e.callAgentToolIn(t, caller, input)
	return resp
}

// callAgentToolIn is callAgentTool that also returns the ID of the
// session the tool was called from.
func (e customAgentEnv) callAgentToolIn(t *testing.T, caller, input string) (fantasy.ToolResponse, string) {
	t.Helper()
	tool, err := e.coord.agentTool(t.Context(), e.cfg.Config().Agents[caller])
	require.NoError(t, err)
	require.NoError(t, e.coord.readyWg.Wait())

	parent, err := e.sessions.Create(t.Context(), "parent")
	require.NoError(t, err)
	ctx := context.WithValue(t.Context(), tools.SessionIDContextKey, parent.ID)
	ctx = context.WithValue(ctx, tools.MessageIDContextKey, "message")
	resp, err := tool.Run(ctx, fantasy.ToolCall{ID: "call", Name: AgentToolName, Input: input})
	require.NoError(t, err)
	return resp, parent.ID
}

const terraformAgentFile = `---
name: terraform
description: Use for Terraform provider and HCL questions.
model: mock/domain-model
---
You are a Terraform specialist. {{.NotATemplate}}
`

// An agent file pins its agent to a model: the sub-agent's requests go to
// that model with the file's instructions and its parent's tools, and the
// spend is priced at that model's rates rather than the main model's.
func TestCustomAgentRunsOnItsOwnModel(t *testing.T) {
	env := newCustomAgentEnv(t, map[string]string{"terraform.md": terraformAgentFile})

	resp := env.callAgentTool(t, config.AgentCoder, `{"prompt":"explain this resource","agent":"terraform"}`)
	require.False(t, resp.IsError, resp.Content)
	require.Equal(t, "answer from domain-model", strings.TrimSpace(resp.Content))

	requests := env.requests()
	require.Len(t, requests, 1)
	require.Equal(t, "domain-model", requests[0].Model)
	require.Contains(t, requests[0].System, "You are a Terraform specialist. {{.NotATemplate}}",
		"the file's instructions are the system prompt, taken literally")
	require.Contains(t, requests[0].System, "Working directory: ")
	for _, tool := range []string{"bash", "edit", "write", "view", "grep"} {
		require.Contains(t, requests[0].Tools, tool, "launched by the coder, it can write")
	}
	for _, tool := range []string{"agent", "agentic_fetch", "question"} {
		require.NotContains(t, requests[0].Tools, tool, "a sub-agent cannot launch agents or ask the user")
	}

	turns := env.turnUsage()
	require.Len(t, turns, 1)
	require.Equal(t, "domain-model", turns[0].Model)
	require.InDelta(t, 0.1, turns[0].Cost, 1e-9, "1000 input tokens at the domain model's $100 per million")
}

// The same agent is read-only when the plan agent launches it: it follows
// its parent's mode.
func TestCustomAgentFollowsTheParentMode(t *testing.T) {
	env := newCustomAgentEnv(t, map[string]string{"terraform.md": terraformAgentFile})

	resp := env.callAgentTool(t, config.AgentPlan, `{"prompt":"explain this resource","agent":"terraform"}`)
	require.False(t, resp.IsError, resp.Content)

	requests := env.requests()
	require.Len(t, requests, 1)
	require.Equal(t, "domain-model", requests[0].Model)
	require.Contains(t, requests[0].Tools, "view")
	require.Contains(t, requests[0].Tools, "grep")
	for _, tool := range []string{"bash", "edit", "multiedit", "write", "download", "fetch"} {
		require.NotContains(t, requests[0].Tools, tool, "launched by the plan agent, it cannot write")
	}
}

// Without the agent parameter the tool still launches the built-in task
// agent on the main model, read-only whoever launches it.
func TestCustomAgentLeavesTheTaskAgentAsDefault(t *testing.T) {
	env := newCustomAgentEnv(t, map[string]string{"terraform.md": terraformAgentFile})

	resp := env.callAgentTool(t, config.AgentCoder, `{"prompt":"find the config loader"}`)
	require.False(t, resp.IsError, resp.Content)
	require.Equal(t, "answer from main-model", strings.TrimSpace(resp.Content))

	requests := env.requests()
	require.Len(t, requests, 1)
	require.Contains(t, requests[0].Tools, "view")
	require.NotContains(t, requests[0].Tools, "bash")
	require.NotContains(t, requests[0].Tools, "edit")

	turns := env.turnUsage()
	require.Len(t, turns, 1)
	require.Equal(t, "main-model", turns[0].Model)
	require.InDelta(t, 0.001, turns[0].Cost, 1e-9)
}

func TestAgentToolAdvertisesCustomAgents(t *testing.T) {
	env := newCustomAgentEnv(t, map[string]string{
		"terraform.md": terraformAgentFile,
		"writer.md":    "---\ndescription: Writes the docs.\n---\nWrite docs.\n",
		"orphan.md":    "---\ndescription: Its provider does not exist.\nmodel: nowhere/nothing\n---\nbody\n",
	})

	info := func(caller string) fantasy.ToolInfo {
		tool, err := env.coord.agentTool(t.Context(), env.cfg.Config().Agents[caller])
		require.NoError(t, err)
		return tool.Info()
	}

	coder := info(config.AgentCoder)
	require.Contains(t, coder.Description, "- terraform: Use for Terraform provider and HCL questions.")
	require.Contains(t, coder.Description, "- writer: Writes the docs.")
	require.NotContains(t, coder.Description, "orphan", "an agent whose model cannot be used is not offered")
	require.Contains(t, coder.Parameters, "agent")
	require.Equal(t, []string{"prompt"}, coder.Required)

	plan := info(config.AgentPlan)
	require.Contains(t, plan.Description, "- terraform:")
	require.Contains(t, plan.Description, "- writer:", "every agent is offered in every mode; the mode decides its tools")

	resp := env.callAgentTool(t, config.AgentCoder, `{"prompt":"go","agent":"orphan"}`)
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, `unknown agent "orphan"`)
	require.Contains(t, resp.Content, "terraform, writer")
	require.Empty(t, env.requests(), "nothing was sent to a provider")
}

// With no agent files the tool is exactly what it was: one parameter.
func TestAgentToolWithoutCustomAgents(t *testing.T) {
	env := newCustomAgentEnv(t, nil)

	tool, err := env.coord.agentTool(t.Context(), env.cfg.Config().Agents[config.AgentCoder])
	require.NoError(t, err)
	info := tool.Info()
	require.Equal(t, agentToolDescription, info.Description)
	require.NotContains(t, info.Parameters, "agent")
	require.Contains(t, info.Parameters, "prompt")
}

// Hooks govern the tool calls a custom agent makes, end to end, with no
// opt-in: the hook is told which agent is calling and from which session,
// and its deny reaches the agent's model.
func TestHooksGovernCustomAgentToolCalls(t *testing.T) {
	env := newCustomAgentEnv(t, map[string]string{
		"terraform.md": "---\ndescription: Terraform questions.\nmodel: mock/tool-model\n---\nYou know Terraform.\n",
	})

	logPath := filepath.Join(t.TempDir(), "hooks.log")
	record := func(label string) string {
		return `echo "` + label + ` $CRUSH_AGENT $CRUSH_SESSION_ID ${CRUSH_PARENT_SESSION_ID:-none} $CRUSH_TOOL_NAME" >> ` + logPath
	}
	cfg := &config.Config{Hooks: map[string][]config.HookConfig{
		hooks.EventPreToolUse: {
			{Command: record("guard") + `; echo "terraform may not glob" >&2; exit 2`},
		},
	}}
	require.NoError(t, cfg.ValidateHooks())
	env.coord.hookRunner = hooks.NewRunner(hooks.Static(cfg.Hooks), env.workingDir, env.workingDir)

	resp, parentID := env.callAgentToolIn(t, config.AgentCoder, `{"prompt":"list the tf files","agent":"terraform"}`)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "tool said:")
	require.Contains(t, resp.Content, "terraform may not glob", "the agent's model was told why the call was blocked")

	logged, err := os.ReadFile(logPath)
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(logged)), "\n")
	require.Len(t, lines, 1, "the hook ran once, for the agent's one tool call: %q", lines)

	fields := strings.Fields(lines[0])
	require.Len(t, fields, 5)
	require.Equal(t, "guard", fields[0])
	require.Equal(t, "terraform", fields[1])
	require.Equal(t, env.sessions.CreateAgentToolSessionID("message", "call"), fields[2], "the call runs in the agent's own session")
	require.Equal(t, parentID, fields[3])
	require.Equal(t, "glob", fields[4])
}

// Nobody can answer a permission prompt raised by a sub-agent of a
// non-interactive run, so its session is approved like the run's own.
// In the TUI the prompt is left for the user.
func TestSubAgentPermissionsFollowTheRunMode(t *testing.T) {
	const providerID = "test-provider"

	ask := func(t *testing.T, interactive bool) (bool, error) {
		env := testEnv(t)
		coord := newTestCoordinator(t, env, providerID, config.ProviderConfig{ID: providerID})
		coord.permissions = permission.NewPermissionService(env.workingDir, false, nil, nil)
		coord.interactive = interactive

		parent, err := env.sessions.Create(t.Context(), "Parent")
		require.NoError(t, err)

		var (
			granted bool
			askErr  error
		)
		agent := newMockAgent(providerID, 4096, func(ctx context.Context, call SessionAgentCall) (*fantasy.AgentResult, error) {
			// A prompt nobody answers is given up on rather than
			// hanging the test.
			ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
			defer cancel()
			granted, askErr = coord.permissions.Request(ctx, permission.CreatePermissionRequest{
				SessionID:  call.SessionID,
				ToolCallID: "inner",
				ToolName:   "bash",
				Action:     "execute",
				Path:       env.workingDir,
			})
			return agentResultWithText("done"), nil
		})
		_, err = coord.runSubAgent(t.Context(), subAgentParams{
			Agent:          agent,
			SessionID:      parent.ID,
			AgentMessageID: "msg",
			ToolCallID:     "call",
			Prompt:         "go",
			SessionTitle:   "sub",
		})
		require.NoError(t, err)
		return granted, askErr
	}

	granted, err := ask(t, false)
	require.NoError(t, err)
	require.True(t, granted, "a non-interactive run approves its sub-agents")

	granted, err = ask(t, true)
	require.ErrorIs(t, err, context.DeadlineExceeded, "the TUI is asked, and here nobody answered")
	require.False(t, granted)
}
