package agent

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strings"

	"charm.land/fantasy"

	"github.com/charmbracelet/crush/internal/agent/prompt"
	"github.com/charmbracelet/crush/internal/agent/tools"
	"github.com/charmbracelet/crush/internal/config"
)

//go:embed templates/agent_tool.md
var agentToolDescription string

// AgentParams is the input of the agent tool. Agent is only offered to
// the model when agent files define agents it can delegate to.
type AgentParams struct {
	Prompt string `json:"prompt" description:"The task for the agent to perform"`
	Agent  string `json:"agent,omitempty" description:"Name of the agent to launch, one of those listed in available_agents. Omit it for the default search agent."`
}

// taskAgentParams is the input of the agent tool when the task agent is
// the only one it can launch.
type taskAgentParams struct {
	Prompt string `json:"prompt" description:"The task for the agent to perform"`
}

const (
	AgentToolName = "agent"
)

// agentTool builds the tool that lets caller launch sub-agents: the
// built-in task agent, which is always read-only, plus every agent
// defined by an agent file. Those run with caller's tools, so they follow
// its mode.
func (c *coordinator) agentTool(ctx context.Context, caller config.Agent) (fantasy.AgentTool, error) {
	agentCfg, ok := c.cfg.Config().Agents[config.AgentTask]
	if !ok {
		return nil, errors.New("task agent not configured")
	}
	prompt, err := taskPrompt(prompt.WithWorkingDir(c.cfg.WorkingDir()))
	if err != nil {
		return nil, err
	}

	taskAgent, err := c.buildAgent(ctx, prompt, agentCfg, true)
	if err != nil {
		return nil, err
	}

	custom := c.usableCustomAgents()
	if len(custom) == 0 {
		return fantasy.NewParallelAgentTool(
			AgentToolName,
			agentToolDescription,
			func(ctx context.Context, params taskAgentParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
				return c.runAgentTool(ctx, taskAgent, "New Agent Session", params.Prompt, call)
			},
		), nil
	}

	return fantasy.NewParallelAgentTool(
		AgentToolName,
		agentToolDescription+availableAgentsDescription(custom),
		func(ctx context.Context, params AgentParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			name := strings.TrimSpace(params.Agent)
			if name == "" || name == config.AgentTask {
				return c.runAgentTool(ctx, taskAgent, "New Agent Session", params.Prompt, call)
			}
			idx := indexAgent(custom, name)
			if idx < 0 {
				return fantasy.NewTextErrorResponse(fmt.Sprintf("unknown agent %q; available agents: %s", name, agentNames(custom))), nil
			}
			// Agents from agent files are built when they are first
			// needed, so the ones a run never launches cost nothing.
			subAgent, err := c.buildCustomAgent(ctx, custom[idx].WithToolsOf(caller))
			if err != nil {
				return fantasy.NewTextErrorResponse(fmt.Sprintf("agent %q cannot be launched: %s", name, err)), nil
			}
			return c.runAgentTool(ctx, subAgent, custom[idx].Name+" Agent Session", params.Prompt, call)
		},
	), nil
}

// runAgentTool runs one agent tool call on the given sub-agent.
func (c *coordinator) runAgentTool(ctx context.Context, subAgent SessionAgent, title, prompt string, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
	if prompt == "" {
		return fantasy.NewTextErrorResponse("prompt is required"), nil
	}

	sessionID := tools.GetSessionFromContext(ctx)
	if sessionID == "" {
		return fantasy.ToolResponse{}, errors.New("session id missing from context")
	}

	agentMessageID := tools.GetMessageFromContext(ctx)
	if agentMessageID == "" {
		return fantasy.ToolResponse{}, errors.New("agent message id missing from context")
	}

	return c.runSubAgent(ctx, subAgentParams{
		Agent:          subAgent,
		SessionID:      sessionID,
		AgentMessageID: agentMessageID,
		ToolCallID:     call.ID,
		Prompt:         prompt,
		SessionTitle:   title,
	})
}

// usableCustomAgents returns the agents from agent files whose model can
// be used right now.
func (c *coordinator) usableCustomAgents() []config.Agent {
	var agents []config.Agent
	for _, agentCfg := range c.cfg.Config().CustomAgents() {
		if c.agentModels(agentCfg, true)().Large.Model == nil {
			continue
		}
		agents = append(agents, agentCfg)
	}
	return agents
}

// buildCustomAgent builds a sub-agent defined by an agent file, ready to
// run: its system prompt and tools are in place when it returns. The
// tools are the ones agentCfg carries, which the caller sets from the
// launching agent.
func (c *coordinator) buildCustomAgent(ctx context.Context, agentCfg config.Agent) (SessionAgent, error) {
	models := c.agentModels(agentCfg, true)
	large := models().Large
	if large.Model == nil {
		if err := c.models.Get().pinnedErrs[agentCfg.ID]; err != nil {
			return nil, err
		}
		return nil, errModelNotSelected
	}

	agentPrompt, err := customAgentPrompt(agentCfg.Prompt, prompt.WithWorkingDir(c.cfg.WorkingDir()))
	if err != nil {
		return nil, err
	}
	systemPrompt, err := agentPrompt.Build(ctx, large.Model.Provider(), large.Model.Model(), c.cfg)
	if err != nil {
		return nil, err
	}
	agentTools, err := c.buildTools(ctx, agentCfg, true)
	if err != nil {
		return nil, err
	}

	subAgent := c.newSessionAgent(models, true)
	subAgent.SetSystemPrompt(systemPrompt)
	subAgent.SetTools(agentTools)
	return subAgent, nil
}

// availableAgentsDescription lists the agents from agent files in the
// agent tool's description, so the model can pick one by its description.
func availableAgentsDescription(agents []config.Agent) string {
	var sb strings.Builder
	sb.WriteString("\n\nSpecialized agents are also available. To launch one, set the `agent` parameter to its name; pick it when the task matches its description. A specialized agent has its own instructions and model and the same tools you have, so hand it the whole task rather than only a search. Do not launch agents in parallel on tasks that edit the same files.\n\n<available_agents>\n")
	for _, agentCfg := range agents {
		fmt.Fprintf(&sb, "- %s: %s\n", agentCfg.ID, agentCfg.Description)
	}
	sb.WriteString("</available_agents>")
	return sb.String()
}

func indexAgent(agents []config.Agent, name string) int {
	for i, agentCfg := range agents {
		if strings.EqualFold(agentCfg.ID, name) {
			return i
		}
	}
	return -1
}

func agentNames(agents []config.Agent) string {
	names := make([]string, len(agents))
	for i, agentCfg := range agents {
		names[i] = agentCfg.ID
	}
	return strings.Join(names, ", ")
}
