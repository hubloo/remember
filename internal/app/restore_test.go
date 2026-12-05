package app_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/hubloo/remember/internal/app"
	"github.com/hubloo/remember/internal/client"
	clientmocks "github.com/hubloo/remember/internal/client/mocks"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/records"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
	"github.com/hubloo/remember/pkg/kit/cli"
)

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

// restored is what the server answers for records, restored again: the ids of those it holds.
func restored(t *testing.T, home config.Home, lines ...string) []uint64 {
	t.Helper()
	rs := make([]*rememberv1.RestoredRecord, len(lines))
	for i, l := range lines {
		rs[i] = &rememberv1.RestoredRecord{}
		require.NoError(t, protojson.Unmarshal([]byte(l), rs[i]))
	}
	answer, err := client.NewAdmin(home).Restore(t.Context(), &rememberv1.RestoreRequest{Person: serverOwner.Name, Records: rs})
	require.NoError(t, err)
	return answer.GetIds()
}

func TestRestoreWritesTheRecordsOfAFileIntoTheMemoryOfTheOwner(t *testing.T) {
	home := home(t)
	started(t, serverConfig(t))
	lines := []string{
		fact("The server keeps one database.", `"ref":"new"`),
		fact("The server keeps two databases.", `"state":"FACT_STATE_REPLACED"`, `"replaced_by_ref":"new"`),
	}
	path := file(t, lines[0], "", lines[1])

	code, stdout, stderr := run(t.Context(), administering(), nil, "restore", path)

	require.Equal(t, 0, code, stderr)
	assert.Equal(t, "Restored 2 of 2 records.\nThe memory of "+serverOwner.Name+" holds the 2 records of "+path+".\n", stdout)
	ids := restored(t, home, lines...)
	require.Len(t, ids, 2)
	assert.NotEqual(t, ids[0], ids[1])
	code, _, stderr = run(t.Context(), administering(), nil, "restore", path)
	require.Equal(t, 0, code, stderr)
	assert.Equal(t, ids, restored(t, home, lines...), "a restore run again writes nothing twice")
}

func TestRestoreRefusesAPersonTheServerDoesNotKnow(t *testing.T) {
	home(t)
	started(t, serverConfig(t))
	path := file(t, fact("Alice reviews in the morning."))

	code, _, stderr := run(t.Context(), administering(), nil, "restore", path, "--person", "nobody")

	assert.Equal(t, cli.ExitRefused, code)
	assert.Contains(t, stderr, "NOT_FOUND")
	assert.Contains(t, stderr, "--from 1")
}

func TestRestoreRefusesARecordTheServerRefuses(t *testing.T) {
	home(t)
	started(t, serverConfig(t))
	path := file(t, fact("One."), `{"kind":"KIND_FACT","level":"LEVEL_USER","created_at":"2026-01-02T03:04:05Z","text":"No nature."}`)

	code, _, stderr := run(t.Context(), administering(), nil, "restore", path)

	assert.Equal(t, cli.ExitRefused, code)
	assert.Contains(t, stderr, "INVALID_ARGUMENT")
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

func TestRestoreWritesTheSummariesAndTheThreadsOfTheServer(t *testing.T) {
	home := home(t)
	started(t, serverConfig(t))
	const project = `"project":{"key":"github.com/golang/go","organization":"github.com/golang","name":"go"},` +
		`"level":"LEVEL_PROJECT","agent":"claude-code","session_id":"s1"`
	summary := `{"kind":"KIND_SESSION_SUMMARY","created_at":"2026-01-02T03:04:05Z",` + project +
		`,"text":"The session moved the database of the server to one file."}`
	thread := `{"kind":"KIND_THREAD","created_at":"2026-01-02T03:05:05Z",` + project +
		`,"text":"Back up the file of the database. Nothing does it yet."}`
	path := file(t, summary, thread)

	code, stdout, stderr := run(t.Context(), administering(), nil, "restore", path)

	require.Equal(t, 0, code, stderr)
	assert.Contains(t, stdout, "Restored 2 of 2 records.")
	ids := restored(t, home, summary, thread)
	require.Len(t, ids, 2)
	c, err := client.New(home, nil)
	require.NoError(t, err)
	got, err := c.Get(t.Context(), &rememberv1.GetRequest{Ids: ids})
	require.NoError(t, err)
	require.Len(t, got.GetRecords(), 2)
	assert.Equal(t, rememberv1.Kind_KIND_SESSION_SUMMARY, got.GetRecords()[0].GetKind())
	assert.Equal(t, "The session moved the database of the server to one file.", got.GetRecords()[0].GetText())
	assert.Equal(t, rememberv1.Kind_KIND_THREAD, got.GetRecords()[1].GetKind())
	assert.Contains(t, got.GetRecords()[1].GetText(), "Back up the file of the database.")
	assert.Equal(t, "github.com/golang/go", got.GetRecords()[1].GetProject().GetKey())
	code, _, stderr = run(t.Context(), administering(), nil, "restore", path)
	require.Equal(t, 0, code, stderr)
	assert.Equal(t, ids, restored(t, home, summary, thread), "the session keeps each summary and each thread once")
}

func TestRestoreWritesTheJournalOfTheServer(t *testing.T) {
	home := home(t)
	started(t, serverConfig(t))
	entry := `{"kind":"KIND_JOURNAL_ENTRY","level":"LEVEL_PROJECT","created_at":"2026-01-02T03:04:05Z",` +
		`"text":"Moved the database of the server to one file.","genre":"JOURNAL_GENRE_CHANGE",` +
		`"agent":"claude-code","session_id":"s1"}`
	path := file(t, entry)

	code, stdout, stderr := run(t.Context(), administering(), nil, "restore", path)

	require.Equal(t, 0, code, stderr)
	assert.Contains(t, stdout, "Restored 1 of 1 records.")
	ids := restored(t, home, entry)
	require.Len(t, ids, 1)
	assert.NotZero(t, ids[0])
	code, _, stderr = run(t.Context(), administering(), nil, "restore", path)
	require.Equal(t, 0, code, stderr)
	assert.Equal(t, ids, restored(t, home, entry), "the journal holds the entry once, however often it is restored")
}
