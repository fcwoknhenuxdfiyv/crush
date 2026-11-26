package tools

import (
	"context"
	_ "embed"
	"fmt"
	"strings"
	"unicode/utf8"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/session"
)

//go:embed session_title.md
var sessionTitleDescription string

const SessionTitleToolName = "session_title"

// SessionTitleMaxLen bounds a title set through the tool. The sidebar and
// terminal title show about 40 characters; anything longer is truncated
// there, so the model is asked to stay well under this.
const SessionTitleMaxLen = 80

type SessionTitleParams struct {
	Title string `json:"title" description:"The new session title: a short label for the current work (under 40 characters is ideal, 80 is the maximum)"`
}

type SessionTitleResponseMetadata struct {
	SessionID string `json:"session_id"`
	Title     string `json:"title"`
	// SubAgent reports that the call came from a sub-agent and so renamed
	// its own child session rather than the one the user sees.
	SubAgent bool `json:"sub_agent,omitempty"`
}

// NewSessionTitleTool lets the agent keep the session title describing the
// current work. Crush otherwise titles a session once, from the first
// prompt, so a long session's header soon stops matching what is going on.
func NewSessionTitleTool(sessions session.Service) fantasy.AgentTool {
	return fantasy.NewAgentTool(
		SessionTitleToolName,
		sessionTitleDescription,
		func(ctx context.Context, params SessionTitleParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			sessionID := GetSessionFromContext(ctx)
			if sessionID == "" {
				return fantasy.ToolResponse{}, fmt.Errorf("session ID is required for setting the session title")
			}

			title := NormalizeSessionTitle(params.Title)
			if title == "" {
				return fantasy.NewTextErrorResponse("Refusing an empty title; pass a short label for the current work."), nil
			}
			if utf8.RuneCountInString(title) > SessionTitleMaxLen {
				return fantasy.NewTextErrorResponse(fmt.Sprintf("Title is %d characters; the maximum is %d. Shorten it to a label, not a sentence.", utf8.RuneCountInString(title), SessionTitleMaxLen)), nil
			}

			current, err := sessions.Get(ctx, sessionID)
			if err != nil {
				return fantasy.ToolResponse{}, fmt.Errorf("failed to get session: %w", err)
			}
			if err := sessions.Rename(ctx, sessionID, title); err != nil {
				return fantasy.ToolResponse{}, fmt.Errorf("failed to rename session: %w", err)
			}

			metadata := SessionTitleResponseMetadata{SessionID: sessionID, Title: title}
			// Only the root session owns the user-visible title. A sub-agent
			// runs in a child session; letting its label climb to the root
			// would let, say, a read-only lookup rename the user's whole
			// session. The child's own title is set and the caller told so.
			if current.ParentSessionID != "" {
				metadata.SubAgent = true
				response := fmt.Sprintf("Sub-agent session title set to %q; the user-visible root session title is left to the root agent.", title)
				return fantasy.WithResponseMetadata(fantasy.NewTextResponse(response), metadata), nil
			}
			return fantasy.WithResponseMetadata(fantasy.NewTextResponse(fmt.Sprintf("Session title set to %q.", title)), metadata), nil
		},
	)
}

// NormalizeSessionTitle trims a title and collapses internal whitespace
// (including newlines) to single spaces, so the label renders on one line.
func NormalizeSessionTitle(title string) string {
	return strings.Join(strings.Fields(title), " ")
}
