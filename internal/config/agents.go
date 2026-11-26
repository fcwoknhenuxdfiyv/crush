package config

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/charmbracelet/crush/internal/skills"
	"gopkg.in/yaml.v3"
)

const (
	agentFileExt       = ".md"
	maxAgentNameLength = 64
)

// subAgentExcludedTools are the tools a sub-agent never gets, whatever
// the agent that launched it has: the ones that launch further
// sub-agents, and the ones that talk to the user or rename their session.
var subAgentExcludedTools = []string{"agent", "agentic_fetch", "question", "session_title"}

// agentFrontmatterFields are the front matter fields Crush reads.
var agentFrontmatterFields = []string{"name", "description", "model", "reasoning_effort"}

var agentNamePattern = regexp.MustCompile(`^[a-zA-Z0-9]+(-[a-zA-Z0-9]+)*$`)

// agentFrontmatter is the YAML front matter of an agent file. The body of
// the file is the agent's system prompt.
type agentFrontmatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	// Model is "provider/model", or the "large" or "small" slot. Empty
	// means the large slot.
	Model string `yaml:"model"`
	// ReasoningEffort is the reasoning level to run a "provider/model"
	// at. Empty means the model's default.
	ReasoningEffort string `yaml:"reasoning_effort"`
}

// IsCustom reports whether the agent was loaded from an agent file.
func (a Agent) IsCustom() bool {
	return a.Path != ""
}

// WithToolsOf returns the agent with the tools and MCP servers of the
// agent that launches it, so a sub-agent follows its parent's mode: read
// only under the plan agent, everything under the coder. Agent files do
// not choose tools; hooks decide what an agent may do with them.
func (a Agent) WithToolsOf(parent Agent) Agent {
	a.AllowedTools = filterSlice(parent.AllowedTools, subAgentExcludedTools, false)
	a.AllowedMCP = parent.AllowedMCP
	return a
}

// CustomAgents returns the agents loaded from agent files, sorted by ID.
func (c *Config) CustomAgents() []Agent {
	var agents []Agent
	for _, a := range c.Agents {
		if a.IsCustom() && !a.Disabled {
			agents = append(agents, a)
		}
	}
	slices.SortFunc(agents, func(a, b Agent) int {
		return strings.Compare(a.ID, b.ID)
	})
	return agents
}

// GlobalAgentsDir returns the directory holding the user's agent files.
// It sits next to the global config file.
func GlobalAgentsDir() string {
	return filepath.Join(filepath.Dir(GlobalConfig()), "agents")
}

// AgentDirs returns the directories searched for agent files, lowest
// precedence first: the user's directory, then the git root of the
// project, then the working directory. An agent in a later directory
// replaces one with the same name from an earlier directory.
func AgentDirs(workingDir string) []string {
	dirs := []string{GlobalAgentsDir()}
	if workingDir == "" {
		return dirs
	}
	projectDir := filepath.Join(".crush", "agents")
	if root := worktreeRoot(workingDir); root != "" && root != workingDir {
		dirs = append(dirs, filepath.Join(root, projectDir))
	}
	return append(dirs, filepath.Join(workingDir, projectDir))
}

// ParseAgentFile reads one agent file. The agent it returns has no tools
// of its own: it is given its parent's when it is launched.
func ParseAgentFile(path string) (Agent, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return Agent{}, err
	}
	frontmatter, body, err := skills.SplitFrontmatter(string(content))
	if err != nil {
		return Agent{}, err
	}
	var fm agentFrontmatter
	if err := yaml.Unmarshal([]byte(frontmatter), &fm); err != nil {
		return Agent{}, fmt.Errorf("parsing frontmatter: %w", err)
	}
	// A field such as "tools" copied from another harness would otherwise
	// look like it restricts the agent when it does nothing.
	var fields map[string]any
	if err := yaml.Unmarshal([]byte(frontmatter), &fields); err == nil {
		var ignored []string
		for field := range fields {
			if !slices.Contains(agentFrontmatterFields, field) {
				ignored = append(ignored, field)
			}
		}
		if len(ignored) > 0 {
			slices.Sort(ignored)
			slog.Warn("Agent file has front matter fields that Crush ignores", "path", path, "fields", strings.Join(ignored, ", "))
		}
	}

	name := cmp.Or(strings.TrimSpace(fm.Name), strings.TrimSuffix(filepath.Base(path), agentFileExt))
	description := strings.Join(strings.Fields(fm.Description), " ")
	prompt := strings.TrimSpace(body)

	var errs []error
	switch {
	case len(name) > maxAgentNameLength:
		errs = append(errs, fmt.Errorf("name exceeds %d characters", maxAgentNameLength))
	case !agentNamePattern.MatchString(name):
		errs = append(errs, fmt.Errorf("name %q must be alphanumeric with single hyphens between words", name))
	case slices.Contains([]string{AgentCoder, AgentPlan, AgentTask}, name):
		errs = append(errs, fmt.Errorf("name %q is reserved for a built-in agent", name))
	}
	if description == "" {
		errs = append(errs, errors.New("description is required"))
	}
	if prompt == "" {
		errs = append(errs, errors.New("the file has no prompt after the front matter"))
	}
	slot, selected, err := parseAgentModel(fm.Model)
	switch {
	case err != nil:
		errs = append(errs, err)
	case selected != nil:
		selected.ReasoningEffort = strings.TrimSpace(fm.ReasoningEffort)
	case fm.ReasoningEffort != "":
		errs = append(errs, errors.New("reasoning_effort needs a \"provider/model\" model"))
	}
	if err := errors.Join(errs...); err != nil {
		return Agent{}, err
	}

	return Agent{
		ID:            name,
		Name:          name,
		Description:   description,
		Model:         slot,
		SelectedModel: selected,
		Prompt:        prompt,
		Path:          path,
	}, nil
}

// parseAgentModel reads the model an agent file asks for: a model slot,
// or a specific "provider/model". Only the first slash separates the two,
// since model IDs may contain slashes themselves.
func parseAgentModel(model string) (SelectedModelType, *SelectedModel, error) {
	model = strings.TrimSpace(model)
	switch model {
	case "", string(SelectedModelTypeLarge):
		return SelectedModelTypeLarge, nil, nil
	case string(SelectedModelTypeSmall):
		return SelectedModelTypeSmall, nil, nil
	}
	provider, id, ok := strings.Cut(model, "/")
	if !ok || provider == "" || id == "" {
		return "", nil, fmt.Errorf("model %q must be \"provider/model\", \"large\" or \"small\"", model)
	}
	return SelectedModelTypeLarge, &SelectedModel{Provider: provider, Model: id}, nil
}

// loadAgentFiles parses every agent file in dirs. Files that cannot be
// used are logged and skipped, so one bad file never hides the others.
func loadAgentFiles(dirs []string) []Agent {
	byName := make(map[string]Agent)
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() || filepath.Ext(entry.Name()) != agentFileExt {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			agent, err := ParseAgentFile(path)
			if err != nil {
				slog.Warn("Skipping an agent file that cannot be used", "path", path, "error", err)
				continue
			}
			byName[agent.ID] = agent
		}
	}
	agents := make([]Agent, 0, len(byName))
	for _, agent := range byName {
		agents = append(agents, agent)
	}
	return agents
}

// addCustomAgents registers the agents defined by agent files in dirs
// next to the built-in ones. SetupAgents must have run first.
func (c *Config) addCustomAgents(dirs []string) {
	for _, agent := range loadAgentFiles(dirs) {
		c.Agents[agent.ID] = agent
	}
}
