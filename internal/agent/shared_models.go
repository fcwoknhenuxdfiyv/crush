package agent

import (
	"context"
	"log/slog"

	"charm.land/catwalk/pkg/catwalk"
	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/config"
)

// ModelSet is the large and small model an agent sends requests through.
type ModelSet struct {
	Large, Small Model
}

// coordinatorModels is every model the coordinator's agents share. On Copilot,
// sub-agents get their own large model so it bills them as agent-initiated;
// elsewhere subLarge is large. The small model is always built that way.
type coordinatorModels struct {
	large, subLarge, small Model
	// pinned holds the model of every agent an agent file pins to one
	// specific model, keyed by agent ID. An agent whose model could not
	// be built has its error in pinnedErrs instead.
	pinned     map[string]Model
	pinnedErrs map[string]error
}

// rebuildModels rebuilds every shared model from the live config and
// publishes them together. Rebuilds are serialized, so one that read an older
// config can never publish over one that read a newer credential.
func (c *coordinator) rebuildModels(ctx context.Context) error {
	c.rebuildMu.Lock()
	defer c.rebuildMu.Unlock()

	large, err := c.buildModel(ctx, config.SelectedModelTypeLarge, false)
	if err != nil {
		return err
	}
	subLarge := large
	if large.ModelCfg.Provider == string(catwalk.InferenceProviderCopilot) {
		subLarge, err = c.buildModel(ctx, config.SelectedModelTypeLarge, true)
		if err != nil {
			return err
		}
	}
	small, err := c.buildModel(ctx, config.SelectedModelTypeSmall, true)
	if err != nil {
		return err
	}
	pinned, pinnedErrs := c.buildPinnedModels(ctx)
	c.models.Set(coordinatorModels{large: large, subLarge: subLarge, small: small, pinned: pinned, pinnedErrs: pinnedErrs})
	return nil
}

// buildPinnedModels builds the model of every agent pinned to a specific
// one. Agents sharing a model share one build. A model that cannot be
// built only takes its own agents out of service, never the others.
func (c *coordinator) buildPinnedModels(ctx context.Context) (map[string]Model, map[string]error) {
	type build struct {
		model Model
		err   error
	}
	pinned := make(map[string]Model)
	errs := make(map[string]error)
	builds := make(map[string]build)
	for _, agentCfg := range c.cfg.Config().CustomAgents() {
		if agentCfg.SelectedModel == nil {
			continue
		}
		label := agentCfg.SelectedModel.Provider + "/" + agentCfg.SelectedModel.Model
		b, ok := builds[label]
		if !ok {
			b.model, b.err = c.buildSelectedModel(ctx, label, *agentCfg.SelectedModel, true)
			if b.err != nil {
				slog.Warn("Agent model cannot be used", "model", label, "error", b.err)
			}
			builds[label] = b
		}
		if b.err != nil {
			errs[agentCfg.ID] = b.err
			continue
		}
		pinned[agentCfg.ID] = b.model
	}
	return pinned, errs
}

// agentModels returns the models an agent sends requests through: the one
// its agent file pins it to, the small model when it asks for that slot,
// and otherwise the models shared by the main agent or the sub-agents.
func (c *coordinator) agentModels(agentCfg config.Agent, isSubAgent bool) func() ModelSet {
	switch {
	case agentCfg.SelectedModel != nil:
		return func() ModelSet {
			m := c.models.Get()
			return ModelSet{Large: m.pinned[agentCfg.ID], Small: m.small}
		}
	case agentCfg.Model == config.SelectedModelTypeSmall:
		return c.smallOnlyModels
	case isSubAgent:
		return c.subAgentModels
	default:
		return c.mainModels
	}
}

func (c *coordinator) mainModels() ModelSet {
	m := c.models.Get()
	return ModelSet{Large: m.large, Small: m.small}
}

func (c *coordinator) subAgentModels() ModelSet {
	m := c.models.Get()
	return ModelSet{Large: m.subLarge, Small: m.small}
}

// smallOnlyModels serves agents that use the small model for everything.
func (c *coordinator) smallOnlyModels() ModelSet {
	m := c.models.Get()
	return ModelSet{Large: m.small, Small: m.small}
}

// currentBuildOf returns the latest build of the model a turn started with, so
// a retry gets a refreshed credential but a model switch waits for the next
// turn.
func (a *sessionAgent) currentBuildOf(started Model) fantasy.LanguageModel {
	m := a.models().Large
	if m.ModelCfg.Provider != started.ModelCfg.Provider || m.ModelCfg.Model != started.ModelCfg.Model {
		return started.Model
	}
	return m.Model
}
