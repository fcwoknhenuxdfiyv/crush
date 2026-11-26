package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/charmbracelet/crush/internal/agent/prompt"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/stretchr/testify/require"
)

// TestCoderPromptSessionTitleGuidance verifies the coder prompt asks the
// agent to keep the session title current only when the session_title
// tool is enabled, so a default setup never references a tool it lacks.
func TestCoderPromptSessionTitleGuidance(t *testing.T) {
	env := testEnv(t)

	crushJSON := `{
  "options": {"disable_default_providers": true, "disable_provider_auto_update": true},
  "providers": {"mock": {"id": "mock", "name": "Mock", "type": "openai",
    "base_url": "http://127.0.0.1:9/v1", "api_key": "test-key",
    "models": [{"id": "mock-model", "name": "Mock", "context_window": 8192, "default_max_tokens": 128}]}},
  "models": {"large": {"provider": "mock", "model": "mock-model"},
             "small": {"provider": "mock", "model": "mock-model"}}
}`
	require.NoError(t, os.WriteFile(filepath.Join(env.workingDir, "crush.json"), []byte(crushJSON), 0o644))

	cfg, err := config.Init(t.Context(), env.workingDir, "", false)
	require.NoError(t, err)
	cfg.SetupAgents()

	p, err := coderPrompt(prompt.WithWorkingDir(env.workingDir))
	require.NoError(t, err)

	systemPrompt, err := p.Build(context.Background(), "mock", "mock-model", cfg)
	require.NoError(t, err)
	require.NotContains(t, systemPrompt, "<session_title>")

	cfg.Config().Options.SessionTitleTool = true
	cfg.SetupAgents()
	systemPrompt, err = p.Build(context.Background(), "mock", "mock-model", cfg)
	require.NoError(t, err)
	require.Contains(t, systemPrompt, "<session_title>")
	require.Contains(t, systemPrompt, "call the `session_title` tool")
}
