package chat

import (
	"strings"
	"testing"

	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func TestAgentAnimLabel(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		input    string
		complete bool
		model    string
		want     string
	}{
		"a named agent":                          {`{"prompt":"go","agent":"terraform"}`, true, "", "Agent - terraform"},
		"a named agent and its model":            {`{"prompt":"go","agent":"terraform"}`, true, "GPT-6.1 Sol", "Agent - terraform (GPT-6.1 Sol)"},
		"no agent named":                         {`{"prompt":"go"}`, true, "Claude Fable 5.2", "Agent - Task (Claude Fable 5.2)"},
		"the built-in agent by name":             {`{"prompt":"go","agent":"task"}`, true, "", "Agent - Task"},
		"streaming, name not here yet":           {`{"prompt":"find the`, false, "", "Agent"},
		"streaming, name already here":           {`{"agent":"terraform","prompt":"find the`, false, "", "Agent - terraform"},
		"streaming, nothing yet":                 {``, false, "", "Agent"},
		"complete but unparseable falls to task": {`not json`, true, "", "Agent - Task"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, agentAnimLabel(tc.input, tc.complete, tc.model))
		})
	}
}

// The animation line of a running agent names the agent, both before
// its first tool call and once nested tool calls are listed above it.
func TestAgentToolRendersAgentNameWithAnimation(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()
	animLine := func(item *AgentToolMessageItem) string {
		lines := strings.Split(strings.TrimRight(ansi.Strip(item.Render(100)), "\n"), "\n")
		return strings.TrimSpace(lines[len(lines)-1])
	}

	running := message.ToolCall{ID: "call", Name: "agent", Input: `{"prompt":"explain this","agent":"terraform"}`, Finished: true}
	item := NewAgentToolMessageItem(&sty, running, nil, false)
	require.True(t, strings.HasPrefix(animLine(item), "Agent - terraform "), animLine(item))

	// The model appears once the agent has reported it, and the change
	// invalidates the cached render.
	before := item.Version()
	item.SetModelName("GPT-6.1 Sol")
	require.Greater(t, item.Version(), before)
	require.True(t, strings.HasPrefix(animLine(item), "Agent - terraform (GPT-6.1 Sol) "), animLine(item))
	unchanged := item.Version()
	item.SetModelName("GPT-6.1 Sol")
	item.SetModelName("")
	require.Equal(t, unchanged, item.Version(), "the same or an empty name changes nothing")

	child := message.ToolCall{ID: "child", Name: "glob", Input: `{"pattern":"*.tf"}`, Finished: true}
	item.AddNestedTool(NewToolMessageItem(&sty, "msg", child, nil, false, ""))
	require.True(t, strings.HasPrefix(animLine(item), "Agent - terraform (GPT-6.1 Sol) "), animLine(item))

	streaming := message.ToolCall{ID: "call-2", Name: "agent", Input: `{"prompt":"expl`, Finished: false}
	pending := ansi.Strip(NewAgentToolMessageItem(&sty, streaming, nil, false).Render(100))
	require.Contains(t, pending, "Agent ")
	require.NotContains(t, pending, "Agent - ", "the agent is not known until its name has streamed in")

	done := NewAgentToolMessageItem(&sty, running, &message.ToolResult{ToolCallID: "call", Content: "done"}, false)
	require.NotContains(t, ansi.Strip(done.Render(100)), "Agent - ", "a finished agent has no animation line")
}
