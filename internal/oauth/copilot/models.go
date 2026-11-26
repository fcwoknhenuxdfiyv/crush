package copilot

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"

	"charm.land/catwalk/pkg/catwalk"
	"github.com/charmbracelet/crush/internal/modelsdev"
	"github.com/charmbracelet/crush/internal/oauth"
)

// APIBaseURL is the Copilot API the Copilot token authorizes.
const APIBaseURL = "https://api.githubcopilot.com"

// modelsEndpoint is a variable so tests can point it at a stub server.
var modelsEndpoint = APIBaseURL + "/models"

// preferredDefaultEffort is used as the default reasoning level when the
// model honors it; the listing carries no default of its own.
const preferredDefaultEffort = "medium"

// modelSupports mirrors the request parameters a model accepts.
type modelSupports struct {
	// ReasoningEffort lists the effort values the model honors.
	ReasoningEffort []string `json:"reasoning_effort"`
	Vision          bool     `json:"vision"`
}

// modelLimits mirrors the token limits of a model.
type modelLimits struct {
	MaxContextWindowTokens int64 `json:"max_context_window_tokens"`
	MaxOutputTokens        int64 `json:"max_output_tokens"`
}

// modelCapabilities mirrors the capabilities block of a model.
type modelCapabilities struct {
	// Type is "chat" for language models; embedding models carry
	// "embeddings".
	Type     string         `json:"type"`
	Supports *modelSupports `json:"supports"`
	Limits   *modelLimits   `json:"limits"`
}

// modelInfo mirrors one entry of the Copilot model listing.
type modelInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// ModelPickerEnabled marks the models the plan lets the user pick;
	// the rest are legacy or internal entries.
	ModelPickerEnabled bool               `json:"model_picker_enabled"`
	Capabilities       *modelCapabilities `json:"capabilities"`
	// SupportedEndpoints lists the API paths that serve the model, such
	// as "/chat/completions" or "/responses".
	SupportedEndpoints []string `json:"supported_endpoints"`
}

type modelsResponse struct {
	Models []modelInfo `json:"data"`
}

// Endpoints the Copilot listing names in supported_endpoints.
const (
	endpointChatCompletions = "/chat/completions"
	endpointResponses       = "/responses"
)

// Catalog is the model catalog the Copilot plan grants.
type Catalog struct {
	Models []catwalk.Model
	// Endpoints maps a model ID to the API paths that serve it. Models
	// the listing gives no endpoints for are absent.
	Endpoints map[string][]string
}

// NeedsResponsesAPI reports whether a model served by the given endpoints
// can only be reached through the Responses API. A model that also takes
// Chat Completions, or whose endpoints are unknown, stays on Chat
// Completions.
func NeedsResponsesAPI(endpoints []string) bool {
	return slices.Contains(endpoints, endpointResponses) && !slices.Contains(endpoints, endpointChatCompletions)
}

// Models fetches the model catalog the Copilot plan grants. Only chat
// models the picker exposes are returned: the listing also carries
// embedding models and retired snapshots.
func Models(ctx context.Context, token *oauth.Token) (Catalog, error) {
	if token == nil {
		return Catalog{}, fmt.Errorf("an OAuth token is required to list Copilot models")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, modelsEndpoint, nil)
	if err != nil {
		return Catalog{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token.AccessToken)
	for k, v := range Headers() {
		req.Header.Set(k, v)
	}

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return Catalog{}, fmt.Errorf("fetch Copilot model catalog: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Catalog{}, fmt.Errorf("read Copilot model catalog: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return Catalog{}, &oauth.TokenExchangeError{
			StatusCode: resp.StatusCode,
			Body:       string(body),
		}
	}

	var mr modelsResponse
	if err := json.Unmarshal(body, &mr); err != nil {
		return Catalog{}, fmt.Errorf("decode Copilot model catalog: %w", err)
	}

	catalog := Catalog{
		Models:    make([]catwalk.Model, 0, len(mr.Models)),
		Endpoints: make(map[string][]string, len(mr.Models)),
	}
	for _, m := range mr.Models {
		if m.ID == "" || !m.ModelPickerEnabled || m.Capabilities == nil || m.Capabilities.Type != "chat" {
			continue
		}
		var (
			levels         []string
			supportsImages bool
			contextWindow  int64
			maxTokens      int64
		)
		if s := m.Capabilities.Supports; s != nil {
			levels = s.ReasoningEffort
			supportsImages = s.Vision
		}
		if l := m.Capabilities.Limits; l != nil {
			contextWindow = l.MaxContextWindowTokens
			maxTokens = l.MaxOutputTokens
		}
		var defaultEffort string
		if slices.Contains(levels, preferredDefaultEffort) {
			defaultEffort = preferredDefaultEffort
		}
		name := m.Name
		if name == "" {
			name = m.ID
		}
		catalog.Models = append(catalog.Models, catwalk.Model{
			ID:                     m.ID,
			Name:                   name,
			ContextWindow:          contextWindow,
			DefaultMaxTokens:       maxTokens,
			CanReason:              len(levels) > 0,
			ReasoningLevels:        levels,
			DefaultReasoningEffort: defaultEffort,
			SupportsImages:         supportsImages,
		})
		if len(m.SupportedEndpoints) > 0 {
			catalog.Endpoints[m.ID] = m.SupportedEndpoints
		}
	}
	if len(catalog.Models) == 0 {
		return Catalog{}, fmt.Errorf("the Copilot model catalog was empty")
	}
	return catalog, nil
}

// MergeModels overlays the live Copilot catalog onto the Catwalk one.
// Catwalk carries tuned defaults the listing lacks, while the listing
// knows which reasoning levels each model honors and, once priced from
// models.dev, what each model costs; models the listing grants but
// Catwalk does not know are appended as-is.
func MergeModels(base, live []catwalk.Model) []catwalk.Model {
	if len(live) == 0 {
		return base
	}
	liveByID := make(map[string]catwalk.Model, len(live))
	for _, m := range live {
		liveByID[m.ID] = m
	}
	merged := make([]catwalk.Model, 0, len(base)+len(live))
	seen := make(map[string]bool, len(base))
	for _, m := range base {
		seen[m.ID] = true
		if l, ok := liveByID[m.ID]; ok {
			if len(l.ReasoningLevels) > 0 {
				m.CanReason = true
				m.ReasoningLevels = l.ReasoningLevels
				if m.DefaultReasoningEffort == "" || !slices.Contains(l.ReasoningLevels, m.DefaultReasoningEffort) {
					m.DefaultReasoningEffort = l.DefaultReasoningEffort
				}
			}
			if l.SupportsImages {
				m.SupportsImages = true
			}
			if m.ContextWindow == 0 {
				m.ContextWindow = l.ContextWindow
			}
			if m.DefaultMaxTokens == 0 {
				m.DefaultMaxTokens = l.DefaultMaxTokens
			}
			if !modelsdev.HasPricing(m) && modelsdev.HasPricing(l) {
				m.CostPer1MIn = l.CostPer1MIn
				m.CostPer1MOut = l.CostPer1MOut
				m.CostPer1MInCached = l.CostPer1MInCached
				m.CostPer1MOutCached = l.CostPer1MOutCached
			}
		}
		merged = append(merged, m)
	}
	for _, m := range live {
		if !seen[m.ID] {
			merged = append(merged, m)
		}
	}
	return merged
}
