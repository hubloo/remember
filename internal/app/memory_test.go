package app_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/mcp"
	"github.com/hubloo/remember/internal/model"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// scripted is the model of both roles, which answers each prompt of the server as its schema asks:
// the recall finds one search and picks nothing, the journal writes each turn as a change, and the
// end of a session writes its summary alone. The entry of a turn waits for written to be closed,
// when the test gives one.
type scripted struct {
	written chan struct{}
}

func (*scripted) Type() string { return "scripted" }

func (s *scripted) New(model.Spec) (model.Model, error) { return s, nil }

func (s *scripted) Complete(ctx context.Context, req model.Request) (model.Response, error) {
	schema := string(req.Schema)
	switch {
	case strings.Contains(schema, "queries"):
		return model.Response{Text: `{"queries":["the database of the server"]}`}, nil
	case strings.Contains(schema, "picks"):
		return model.Response{Text: `{"picks":[]}`}, nil
	case strings.Contains(schema, "trivial"):
		if s.written != nil {
			select {
			case <-s.written:
			case <-ctx.Done():
				return model.Response{}, ctx.Err()
			}
		}
		return model.Response{Text: `{"genre":"change","line":"Moved the database of the server to one file.",` +
			`"why":"One file is simpler to back up.","files":[]}`}, nil
	case strings.Contains(schema, "threads_left"):
		return model.Response{Text: `{"summary":"The session moved the database of the server to one file.",` +
			`"threads_closed":[],"threads_left":[],"facts":[]}`}, nil
	}
	return model.Response{}, model.ErrFailed
}

// scripting starts the server of home with s as the model of both roles, and returns the client of
// its socket.
func scripting(t *testing.T, home config.Home, s *scripted) client.Client {
	t.Helper()
	require.NoError(t, os.WriteFile(home.ConfigFile(), []byte(""+
		"providers:\n"+
		"  scripted: { type: scripted }\n"+
		"models:\n"+
		"  fast: { provider: scripted, model: any }\n"+
		"  strong: { provider: scripted, model: any }\n"), 0o600))
	started(t, serverConfig(t), fx.Provide(model.AsFactory(func() *scripted { return s })))
	c, err := client.New(home, nil)
	require.NoError(t, err)
	return c
}

func TestRunKeepsTheTurnsAndEndsTheSessionOnceItsJournalIsWritten(t *testing.T) {
	home := home(t)
	s := &scripted{written: make(chan struct{})}
	c := scripting(t, home, s)
	at := time.Now().Add(-time.Minute)
	turn := &rememberv1.TurnTrace{
		Agent: "claude-code", SessionId: "s1", TurnIndex: 1,
		StartedAt: timestamppb.New(at), EndedAt: timestamppb.New(at.Add(30 * time.Second)),
		UserMessage: "Keep the database in one file.", Answer: "The database is one file now.",
	}

	submitted, err := c.SubmitTurns(t.Context(), &rememberv1.SubmitTurnsRequest{Turns: []*rememberv1.TurnTrace{turn}})
	require.NoError(t, err)
	require.Len(t, submitted.GetAccepted(), 1)
	_, err = c.EndSession(t.Context(), &rememberv1.EndSessionRequest{
		SessionId: "s1", Agent: "claude-code", Reason: rememberv1.SessionEndReason_SESSION_END_REASON_EXITED, TurnCount: 1,
	})
	require.NoError(t, err)
	// The end waits for the entry of the last turn, which the journal writes now: its end follows
	// at once, rather than at the next poll of the runner, a minute later.
	close(s.written)

	require.Eventually(t, func() bool {
		found, err := c.Search(t.Context(), &rememberv1.SearchRequest{Query: "database file", Scope: rememberv1.SearchScope_SEARCH_SCOPE_ALL})
		if err != nil {
			return false
		}
		kinds := map[rememberv1.Kind]bool{}
		for _, r := range found.GetResults() {
			kinds[r.GetKind()] = true
		}
		return kinds[rememberv1.Kind_KIND_JOURNAL_ENTRY] && kinds[rememberv1.Kind_KIND_SESSION_SUMMARY]
	}, 30*time.Second, 10*time.Millisecond, "the entry of the turn and the summary of the session are in the memory")
	recap, err := c.GetRecap(t.Context(), &rememberv1.GetRecapRequest{})
	require.NoError(t, err)
	assert.Empty(t, recap.GetText(), "the recap tells the facts and the open threads, and the session left none")
}

func TestAReplacesThatNamesAThreadIsRefusedWithItsKind(t *testing.T) {
	home := home(t)
	started(t, serverConfig(t))
	thread := `{"kind":"KIND_THREAD","created_at":"2026-01-02T03:05:05Z","agent":"claude-code","session_id":"s1",` +
		`"text":"Back up the file of the database. Nothing does it yet."}`
	ids := restored(t, home, thread)
	require.Len(t, ids, 1)
	c, err := client.New(home, nil)
	require.NoError(t, err)
	memory := client.NewMemory(c)
	correction := func(replaces mcp.ID) mcp.Fact {
		return mcp.Fact{Statement: "The database of the server is backed up nightly.", Why: "It holds the memory.", Replaces: replaces}
	}

	_, named := memory.Remember(t.Context(), correction(mcp.ID(ids[0])))
	_, unheard := memory.Remember(t.Context(), correction(mcp.ID(ids[0]+1000)))
	require.NoError(t, memory.Forget(t.Context(), mcp.ID(ids[0])))
	_, forgotten := memory.Remember(t.Context(), correction(mcp.ID(ids[0])))

	notAFact, ok := errors.AsType[*mcp.NotAFactError](named)
	require.True(t, ok, named)
	assert.Equal(t, "thread", notAFact.Kind)
	for name, err := range map[string]error{"unheard": unheard, "forgotten": forgotten} {
		require.ErrorIs(t, err, mcp.ErrNotFound, name)
		_, notAFact := errors.AsType[*mcp.NotAFactError](err)
		assert.False(t, notAFact, name)
	}
	found, err := c.Search(t.Context(), &rememberv1.SearchRequest{Query: "backed up nightly", Scope: rememberv1.SearchScope_SEARCH_SCOPE_ALL})
	require.NoError(t, err)
	assert.Empty(t, found.GetResults(), "nothing was written")
}
