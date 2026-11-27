package model

import (
	"testing"

	"charm.land/catwalk/pkg/catwalk"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/csync"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func agentsTestUI(agents map[string]config.Agent) *UI {
	providers := csync.NewMap[string, config.ProviderConfig]()
	providers.Set("copilot", config.ProviderConfig{ID: "copilot", Models: []catwalk.Model{
		{ID: "gpt-6.1-sol", Name: "GPT-6.1 Sol"},
		{ID: "claude-fable-5.2", Name: "Claude Fable 5.2"},
	}})
	st := styles.CharmtonePantera()
	return &UI{com: &common.Common{
		Styles: &st,
		Workspace: &testWorkspace{cfg: &config.Config{
			Options:   &config.Options{},
			Providers: providers,
			Models: map[config.SelectedModelType]config.SelectedModel{
				config.SelectedModelTypeLarge: {Provider: "copilot", Model: "claude-fable-5.2"},
			},
			Agents: agents,
		}},
	}}
}

// The agents section lists the agents from agent files, not the built-in
// ones, each with the model it runs on.
func TestAgentStatusItems(t *testing.T) {
	t.Parallel()

	ui := agentsTestUI(map[string]config.Agent{
		config.AgentCoder: {ID: config.AgentCoder, Model: config.SelectedModelTypeLarge},
		"terraform": {
			ID: "terraform", Path: "/agents/terraform.md", Model: config.SelectedModelTypeLarge,
			SelectedModel: &config.SelectedModel{Provider: "copilot", Model: "gpt-6.1-sol"},
		},
		"docs": {ID: "docs", Path: "/agents/docs.md", Model: config.SelectedModelTypeLarge},
		"orphan": {
			ID: "orphan", Path: "/agents/orphan.md", Model: config.SelectedModelTypeLarge,
			SelectedModel: &config.SelectedModel{Provider: "nowhere", Model: "nothing"},
		},
		"quick": {ID: "quick", Path: "/agents/quick.md", Model: config.SelectedModelTypeSmall},
	})
	st := ui.com.Styles

	items := ui.agentStatusItems()
	require.Len(t, items, 4)

	byName := map[string]skillStatusItem{}
	var names []string
	for _, item := range items {
		byName[item.name] = item
		names = append(names, item.name)
	}
	require.Equal(t, []string{"docs", "orphan", "quick", "terraform"}, names, "sorted by name, built-ins left out")

	require.Equal(t, "GPT-6.1 Sol", byName["terraform"].description, "a pinned model shows its display name")
	require.Equal(t, st.Resource.OnlineIcon.String(), byName["terraform"].icon)
	require.Equal(t, "Claude Fable 5.2", byName["docs"].description, "an unpinned agent shows the model of its slot")

	require.Equal(t, "nothing", byName["orphan"].description)
	require.Equal(t, st.Resource.ErrorIcon.String(), byName["orphan"].icon, "a model Crush does not know cannot be launched")
	require.Equal(t, st.Resource.ErrorIcon.String(), byName["quick"].icon, "no model is selected for the small slot")
}

func TestAgentsInfo(t *testing.T) {
	t.Parallel()

	none := ansi.Strip(agentsTestUI(nil).agentsInfo(30, 5, false))
	require.Contains(t, none, "Agents")
	require.Contains(t, none, "None")

	ui := agentsTestUI(map[string]config.Agent{
		"terraform": {
			ID: "terraform", Path: "/agents/terraform.md", Model: config.SelectedModelTypeLarge,
			SelectedModel: &config.SelectedModel{Provider: "copilot", Model: "gpt-6.1-sol"},
		},
		"docs":   {ID: "docs", Path: "/agents/docs.md", Model: config.SelectedModelTypeLarge},
		"review": {ID: "review", Path: "/agents/review.md", Model: config.SelectedModelTypeLarge},
	})
	all := ansi.Strip(ui.agentsInfo(40, 5, false))
	require.Contains(t, all, "terraform")
	require.Contains(t, all, "GPT-6.1 Sol")

	capped := ansi.Strip(ui.agentsInfo(40, 2, false))
	require.Contains(t, capped, "docs")
	require.Contains(t, capped, "and 2 more")
	require.NotContains(t, capped, "terraform")
}
