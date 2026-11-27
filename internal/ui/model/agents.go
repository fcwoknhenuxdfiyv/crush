package model

import (
	"fmt"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/ui/common"
)

// agentsInfo renders the section listing the agents defined by agent
// files, each with the model it runs on.
func (m *UI) agentsInfo(width, maxItems int, isSection bool) string {
	t := m.com.Styles

	title := t.Resource.Heading.Render("Agents")
	if isSection {
		title = common.Section(t, title, width)
	}

	items := m.agentStatusItems()
	if len(items) == 0 {
		list := t.Resource.AdditionalText.Render("None")
		return lipgloss.NewStyle().Width(width).Render(fmt.Sprintf("%s\n\n%s", title, list))
	}

	list := skillsList(t, items, width, maxItems)
	return lipgloss.NewStyle().Width(width).Render(fmt.Sprintf("%s\n\n%s", title, list))
}

// agentStatusItems returns one row per agent file, sorted by name. An
// agent pinned to a model Crush does not know is marked as an error,
// since it cannot be launched.
func (m *UI) agentStatusItems() []skillStatusItem {
	if m.com == nil || m.com.Workspace == nil {
		return nil
	}
	cfg := m.com.Config()
	if cfg == nil {
		return nil
	}
	t := m.com.Styles

	var items []skillStatusItem
	for _, agent := range cfg.CustomAgents() {
		modelName, usable := agentModelName(cfg, agent)
		icon := t.Resource.OnlineIcon.String()
		if !usable {
			icon = t.Resource.ErrorIcon.String()
		}
		items = append(items, skillStatusItem{
			icon:        icon,
			name:        agent.ID,
			title:       t.Resource.Name.Render(agent.ID),
			description: modelName,
		})
	}
	return items
}

// agentModelName returns the display name of the model an agent runs on,
// and whether Crush knows that model.
func agentModelName(cfg *config.Config, agent config.Agent) (string, bool) {
	selected, ok := cfg.Models[agent.Model]
	if agent.SelectedModel != nil {
		selected, ok = *agent.SelectedModel, true
	}
	if !ok {
		return string(agent.Model), false
	}
	if model := cfg.GetModel(selected.Provider, selected.Model); model != nil {
		if model.Name != "" {
			return model.Name, true
		}
		return selected.Model, true
	}
	return selected.Model, false
}
