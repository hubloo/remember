package app_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/app"
	"github.com/hubloo/remember/internal/client"
	clientmocks "github.com/hubloo/remember/internal/client/mocks"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
	"github.com/hubloo/remember/pkg/kit/cli"
)

// facts keeps the facts a restore writes, in memory, as the keeper of the facts would: a fact of
// the same text written again keeps its id.
type facts struct {
	mu      sync.Mutex
	byText  map[string]int64
	written []records.Restored
	people  map[int64]bool
}

func newFacts() *facts {
	return &facts{byText: map[string]int64{}, people: map[int64]bool{}}
}

// keeper is the KindKeeper of the facts, for the records of the server.
func (f *facts) keeper() records.KindKeeper {
	return records.KindKeeper{Kind: store.KindFact, Keeper: func(store.Tx) records.Keeper { return factKeeper{f} }}
}

// persons is how many people the facts were restored for.
func (f *facts) persons() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.people)
}

func (f *facts) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.written)
}

type factKeeper struct{ *facts }

func (k factKeeper) Restore(_ context.Context, person int64, r records.Restored) (int64, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.people[person] = true
	if id, ok := k.byText[r.Text]; ok {
		return id, nil
	}
	id := int64(len(k.byText) + 100)
	k.byText[r.Text] = id
	k.written = append(k.written, r)
	return id, nil
}

func (factKeeper) Get(context.Context, int64, []int64) ([]records.Record, error) { return nil, nil }

func (factKeeper) Delete(context.Context, int64, int64) (records.Text, error) {
	return records.Text{}, records.ErrNotFound
}

func (factKeeper) Texts(context.Context, int64, []int64) ([]records.Text, error) { return nil, nil }

func (factKeeper) Rewrite(context.Context, int64, records.Text) error { return records.ErrNotFound }

func (factKeeper) OfSessions(context.Context, int64, []records.SessionKey) ([]int64, error) {
	return nil, nil
}

// restoring starts a server on the home of the test whose facts f keeps.
func restoring(t *testing.T, f *facts) {
	t.Helper()
	started(t, serverConfig(t), fx.Provide(records.AsKeeper(f.keeper)))
}

// fact is the line of a fact of a file of records.
func fact(text string, extra ...string) string {
	fields := append([]string{
		`"kind":"KIND_FACT"`, `"level":"LEVEL_USER"`, `"created_at":"2026-01-02T03:04:05Z"`,
		fmt.Sprintf("%q:%q", "text", text), `"nature":"FACT_NATURE_RULE"`, `"origin":"FACT_ORIGIN_SAID_BY_USER"`,
	}, extra...)
	return "{" + strings.Join(fields, ",") + "}"
}

// file writes lines into a file of records of the test, and returns its path.
func file(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "records.jsonl")
	require.NoError(t, os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600))
	return path
}

func TestRestoreWritesTheRecordsOfAFileIntoTheMemoryOfTheOwner(t *testing.T) {
	home(t)
	f := newFacts()
	restoring(t, f)
	path := file(t,
		fact("The server keeps one database.", `"ref":"new"`),
		"",
		fact("The server keeps two databases.", `"state":"FACT_STATE_REPLACED"`, `"replaced_by_ref":"new"`),
	)

	code, stdout, stderr := run(t.Context(), administering(), nil, "restore", path)

	require.Equal(t, 0, code, stderr)
	assert.Equal(t, "Restored 2 of 2 records.\nThe memory of "+account(t)+" holds the 2 records of "+path+".\n", stdout)
	require.Equal(t, 2, f.count())
	assert.Equal(t, 1, f.persons())

	code, _, stderr = run(t.Context(), administering(), nil, "restore", path)

	require.Equal(t, 0, code, stderr)
	assert.Equal(t, 2, f.count(), "a restore run again writes nothing twice")
}

func TestRestoreRefusesAPersonTheServerDoesNotKnow(t *testing.T) {
	home(t)
	f := newFacts()
	restoring(t, f)
	path := file(t, fact("Alice reviews in the morning."))

	code, _, stderr := run(t.Context(), administering(), nil, "restore", path, "--person", "nobody")

	assert.Equal(t, cli.ExitRefused, code)
	assert.Contains(t, stderr, "NOT_FOUND")
	assert.Contains(t, stderr, "--from 1")
	assert.Zero(t, f.count())
}

func TestRestoreRefusesAKindTheServerDoesNotKeep(t *testing.T) {
	home(t)
	restoring(t, newFacts())
	path := file(t, `{"kind":"KIND_THREAD","level":"LEVEL_PROJECT","created_at":"2026-01-02T03:04:05Z","text":"A thread."}`)

	code, _, stderr := run(t.Context(), administering(), nil, "restore", path)

	assert.NotZero(t, code)
	assert.Contains(t, stderr, "restore the records from line 1")
}

func TestRestoreSendsBatchesTheServerTakes(t *testing.T) {
	var sent [][]string
	admin := ownedBy(t, "ada")
	admin.EXPECT().Restore(mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, req *rememberv1.RestoreRequest) (*rememberv1.RestoreResponse, error) {
			assert.Equal(t, "ada", req.GetPerson())
			var texts []string
			for _, r := range req.GetRecords() {
				texts = append(texts, r.GetText())
			}
			sent = append(sent, texts)
			return &rememberv1.RestoreResponse{Ids: make([]uint64, len(texts))}, nil
		})
	home(t)
	lines := make([]string, 0, 1001)
	for i := range 1001 {
		lines = append(lines, fact(fmt.Sprintf("Fact %d.", i)))
	}

	code, stdout, stderr := run(t.Context(), administeringWith(admin), nil, "restore", file(t, lines...))

	require.Equal(t, 0, code, stderr)
	require.Len(t, sent, 3)
	assert.Len(t, sent[0], records.RestoreLimit)
	assert.Len(t, sent[1], records.RestoreLimit)
	assert.Equal(t, []string{"Fact 1000."}, sent[2])
	assert.Contains(t, stdout, "Restored 500 of 1001 records.\nRestored 1000 of 1001 records.\nRestored 1001 of 1001 records.\n")
}

func TestRestoreSaysWhereToGoOnAfterABatchFails(t *testing.T) {
	admin := ownedBy(t, "ada")
	admin.EXPECT().Restore(mock.Anything, mock.Anything).Return(&rememberv1.RestoreResponse{}, nil).Once()
	admin.EXPECT().Restore(mock.Anything, mock.Anything).Return(nil, fmt.Errorf("send: %w", client.ErrUnreachable)).Once()
	home(t)
	lines := make([]string, 0, 600)
	for i := range 600 {
		lines = append(lines, fact(fmt.Sprintf("Fact %d.", i)))
	}
	path := file(t, lines...)

	code, stdout, stderr := run(t.Context(), administeringWith(admin), nil, "restore", path)

	assert.Equal(t, cli.ExitFailed, code)
	assert.Equal(t, "Restored 500 of 600 records.\n", stdout)
	assert.Contains(t, stderr, "restore the records from line 501")
	assert.Contains(t, stderr, "500 of 600 are restored: go on with `remember restore "+path+" --from 501`")
}

func TestRestoreGoesOnFromALine(t *testing.T) {
	var sent []string
	admin := clientmocks.NewAdmin(t)
	admin.EXPECT().Restore(mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, req *rememberv1.RestoreRequest) (*rememberv1.RestoreResponse, error) {
			assert.Equal(t, "alice", req.GetPerson())
			for _, r := range req.GetRecords() {
				sent = append(sent, r.GetText())
			}
			return &rememberv1.RestoreResponse{}, nil
		})
	home(t)
	path := file(t,
		fact("Old.", `"state":"FACT_STATE_REPLACED"`, `"replaced_by_ref":"new"`),
		fact("Skipped."),
		fact("New.", `"ref":"new"`),
		fact("Kept."),
	)

	code, stdout, stderr := run(t.Context(), administeringWith(admin), nil, "restore", path, "--person", "alice", "--from", "3")

	require.Equal(t, 0, code, stderr)
	assert.Equal(t, []string{"Kept."}, sent, "a group linked by its refs that starts before the line was written whole")
	assert.Contains(t, stdout, "Restored 1 of 1 records.")
}

func TestRestoreKeepsTheRecordsLinkedByTheirRefsInOneBatch(t *testing.T) {
	var sent [][]string
	admin := ownedBy(t, "ada")
	admin.EXPECT().Restore(mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, req *rememberv1.RestoreRequest) (*rememberv1.RestoreResponse, error) {
			var texts []string
			for _, r := range req.GetRecords() {
				texts = append(texts, r.GetText())
			}
			sent = append(sent, texts)
			return &rememberv1.RestoreResponse{}, nil
		})
	home(t)
	lines := []string{fact("Old.", `"state":"FACT_STATE_REPLACED"`, `"replaced_by_ref":"new"`)}
	for i := range 499 {
		lines = append(lines, fact(fmt.Sprintf("Fact %d.", i)))
	}
	lines = append(lines, fact("New.", `"ref":"new"`))

	code, _, stderr := run(t.Context(), administeringWith(admin), nil, "restore", file(t, lines...))

	require.Equal(t, 0, code, stderr)
	require.Len(t, sent, 2)
	assert.Equal(t, []string{"Old.", "New."}, sent[0][:2])
	assert.Len(t, sent[0], records.RestoreLimit)
	assert.Equal(t, []string{"Fact 498."}, sent[1])
}

func TestRestoreRefusesAFileItCannotSend(t *testing.T) {
	big := strings.Repeat("a", 9<<20)
	for name, tc := range map[string]struct {
		lines []string
		says  string
	}{
		"no json":         {lines: []string{fact("One."), "not json"}, says: "line 2 is no RestoredRecord"},
		"unknown field":   {lines: []string{`{"kind":"KIND_FACT","texte":"One."}`}, says: "line 1 is no RestoredRecord"},
		"a ref twice":     {lines: []string{fact("One.", `"ref":"a"`), fact("Two.", `"ref":"a"`)}, says: "the ref of line 2 is the ref of line 1 already"},
		"a ref not there": {lines: []string{fact("One.", `"replaced_by_ref":"b"`)}, says: "the replaced_by_ref of line 1 names no ref of the file"},
		"a line too long": {lines: []string{fact("One."), "", fact(big)}, says: ": line 3 is over"},
		"a group too heavy": {
			lines: []string{fact(big[:5<<20], `"ref":"a"`), fact(big[:5<<20], `"replaced_by_ref":"a"`)},
			says:  "the 2 records linked by their refs from line 1 weigh more than a restore sends at once",
		},
	} {
		t.Run(name, func(t *testing.T) {
			home(t)

			code, _, stderr := run(t.Context(), administeringWith(clientmocks.NewAdmin(t)), nil, "restore", file(t, tc.lines...))

			assert.Equal(t, cli.ExitRefused, code)
			assert.Contains(t, stderr, app.ErrInvalidRestoreFile.Error())
			assert.Contains(t, stderr, tc.says)
		})
	}
}

func TestRestoreRefusesAFileItCannotOpen(t *testing.T) {
	home(t)

	code, _, stderr := run(t.Context(), administeringWith(clientmocks.NewAdmin(t)), nil, "restore", filepath.Join(t.TempDir(), "none.jsonl"))

	assert.Equal(t, cli.ExitRefused, code)
	assert.Contains(t, stderr, "open the records")
}

func TestRestoreNeedsTheOwnerOfTheServer(t *testing.T) {
	for name, tc := range map[string]struct {
		people *rememberv1.ListPeopleResponse
		err    error
		says   string
	}{
		"no machine of its own": {people: &rememberv1.ListPeopleResponse{People: []*rememberv1.AdminPerson{{
			Person: &rememberv1.Person{Name: "alice"}, Machines: []*rememberv1.Machine{{Id: 2, KeyId: "k"}},
		}}}, says: "UNEXPECTED_ANSWER"},
		"no answer": {err: fmt.Errorf("dial: %w", client.ErrUnreachable), says: "find the owner of the server"},
	} {
		t.Run(name, func(t *testing.T) {
			admin := clientmocks.NewAdmin(t)
			admin.EXPECT().ListPeople(mock.Anything, mock.Anything).Return(tc.people, tc.err)
			home(t)

			code, _, stderr := run(t.Context(), administeringWith(admin), nil, "restore", file(t, fact("One.")))

			assert.Equal(t, cli.ExitFailed, code)
			assert.Contains(t, stderr, tc.says)
		})
	}
}

// ownedBy is an Admin whose server is owned by name.
func ownedBy(t *testing.T, name string) *clientmocks.Admin {
	t.Helper()
	admin := clientmocks.NewAdmin(t)
	admin.EXPECT().ListPeople(mock.Anything, mock.Anything).Return(&rememberv1.ListPeopleResponse{People: []*rememberv1.AdminPerson{
		{Person: &rememberv1.Person{Id: 2, Name: "alice"}, Machines: []*rememberv1.Machine{{Id: 2, KeyId: "k"}}},
		{Person: &rememberv1.Person{Id: 1, Name: name}, Machines: []*rememberv1.Machine{{Id: 1}}},
	}}, nil)
	return admin
}
