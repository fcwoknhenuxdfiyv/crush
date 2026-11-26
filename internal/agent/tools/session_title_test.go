package tools

import (
	"context"
	"encoding/json"
	"testing"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/stretchr/testify/require"
)

type renamingSessionService struct {
	*mockSessionService
	renamed map[string]string
}

func newRenamingSessionService() *renamingSessionService {
	return &renamingSessionService{mockSessionService: newMockSessionService(), renamed: map[string]string{}}
}

func (m *renamingSessionService) Rename(ctx context.Context, id string, title string) error {
	m.renamed[id] = title
	return nil
}

func callSessionTitle(t *testing.T, sessions session.Service, sessionID, title string) fantasy.ToolResponse {
	t.Helper()
	ctx := t.Context()
	if sessionID != "" {
		ctx = context.WithValue(ctx, SessionIDContextKey, sessionID)
	}
	input, err := json.Marshal(SessionTitleParams{Title: title})
	require.NoError(t, err)
	resp, err := NewSessionTitleTool(sessions).Run(ctx, fantasy.ToolCall{ID: "call-1", Name: SessionTitleToolName, Input: string(input)})
	require.NoError(t, err)
	return resp
}

func TestSessionTitleToolRenamesRootSession(t *testing.T) {
	t.Parallel()
	sessions := newRenamingSessionService()
	_, err := sessions.Save(t.Context(), session.Session{ID: "root", Title: "Untitled Session"})
	require.NoError(t, err)

	resp := callSessionTitle(t, sessions, "root", "  MORPH-17751\n QA   hand-off ")
	require.False(t, resp.IsError)
	require.Equal(t, "MORPH-17751 QA hand-off", sessions.renamed["root"])
	require.Contains(t, resp.Content, `Session title set to "MORPH-17751 QA hand-off"`)

	var meta SessionTitleResponseMetadata
	require.NoError(t, json.Unmarshal([]byte(resp.Metadata), &meta))
	require.Equal(t, "root", meta.SessionID)
	require.False(t, meta.SubAgent)
}

func TestSessionTitleToolSubAgentKeepsRootTitle(t *testing.T) {
	t.Parallel()
	sessions := newRenamingSessionService()
	_, err := sessions.Save(t.Context(), session.Session{ID: "root", Title: "Main work"})
	require.NoError(t, err)
	_, err = sessions.Save(t.Context(), session.Session{ID: "child", ParentSessionID: "root"})
	require.NoError(t, err)

	resp := callSessionTitle(t, sessions, "child", "Jira lookup")
	require.False(t, resp.IsError)
	require.Equal(t, "Jira lookup", sessions.renamed["child"])
	_, rootRenamed := sessions.renamed["root"]
	require.False(t, rootRenamed, "a sub-agent must not rename the user-visible session")
	require.Contains(t, resp.Content, "Sub-agent session title set")

	var meta SessionTitleResponseMetadata
	require.NoError(t, json.Unmarshal([]byte(resp.Metadata), &meta))
	require.True(t, meta.SubAgent)
}

func TestSessionTitleToolRejectsBadTitles(t *testing.T) {
	t.Parallel()
	sessions := newRenamingSessionService()
	_, err := sessions.Save(t.Context(), session.Session{ID: "root"})
	require.NoError(t, err)

	resp := callSessionTitle(t, sessions, "root", "   \n ")
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "empty title")

	long := make([]byte, SessionTitleMaxLen+1)
	for i := range long {
		long[i] = 'x'
	}
	resp = callSessionTitle(t, sessions, "root", string(long))
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "maximum is 80")
	require.Empty(t, sessions.renamed)
}

func TestSessionTitleToolRequiresSession(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	input, err := json.Marshal(SessionTitleParams{Title: "x"})
	require.NoError(t, err)
	_, err = NewSessionTitleTool(newRenamingSessionService()).Run(ctx, fantasy.ToolCall{ID: "call-1", Name: SessionTitleToolName, Input: string(input)})
	require.Error(t, err)
}
