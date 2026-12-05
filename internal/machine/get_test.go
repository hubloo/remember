package machine_test

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hubloo/remember/internal/client"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
	"github.com/hubloo/remember/pkg/kit/cli"
)

// getting answers a get with the records of 1204 and 1300, of those it is asked, and keeps what it
// was asked.
func getting(asked *rememberv1.GetRequest) http.HandlerFunc {
	held := map[uint64]*rememberv1.Record{
		1204: {
			Id: 1204, Kind: rememberv1.Kind_KIND_FACT, Level: rememberv1.Level_LEVEL_PROJECT,
			Project:   &rememberv1.ProjectRef{Key: golang.Key, Organization: golang.Organization, Name: golang.Name},
			CreatedAt: timestamppb.New(written), Text: "The tests of the runtime run with -short on a laptop.", ReplacedBy: 1300,
		},
		1300: {
			Id: 1300, Kind: rememberv1.Kind_KIND_FACT, Level: rememberv1.Level_LEVEL_USER,
			CreatedAt: timestamppb.New(written), Text: "The tests run with -short on any laptop.\n\nEven a fast one.",
		},
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if err := readMessage(r, asked); err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error())
			return
		}
		found := &rememberv1.GetResponse{}
		for _, id := range asked.GetIds() {
			if record, ok := held[id]; ok {
				found.Records = append(found.Records, record)
			} else {
				found.NotFound = append(found.NotFound, id)
			}
		}
		writeMessage(w, r, http.StatusOK, found)
	}
}

func TestGetPrintsTheEntriesOfTheToolInTheOrderAsked(t *testing.T) {
	home := homes(t)
	asked := &rememberv1.GetRequest{}
	serveSocket(t, home, api{"POST /v1/get": getting(asked)})

	r := run(t, []string{"get", "1300", "#1204", "5", "#1300"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, "#1300 (fact · user · 2026-11-30)\nThe tests run with -short on any laptop.\n\nEven a fast one.\n"+
		"---\n"+
		"#1204 (fact · go · 2026-11-30 · replaced by #1300)\nThe tests of the runtime run with -short on a laptop.\n"+
		"---\n"+
		"#5 not found\n", r.out)
	assert.ElementsMatch(t, []uint64{1300, 1204, 5}, asked.GetIds(), "each id once")
}

func TestGetRefusesWhatIsNoID(t *testing.T) {
	homes(t)
	for _, id := range []string{"abc", "0", "#-3", "#"} {
		r := run(t, []string{"get", "1204", id})

		assert.Equal(t, cli.ExitRefused, r.code, id)
		assert.Equal(t, "remember: argument 2 is no id: an id is a number from 1, such as 1204 or #1204\n", r.errOut, id)
	}
}

func TestGetSaysWhenTheServerIsUnreachable(t *testing.T) {
	homes(t)

	r := run(t, []string{"get", "1204"})

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Contains(t, r.errOut, "the server of this machine is unreachable")
	assert.Contains(t, r.errOut, "; nothing was read\n")
}

func TestGetNeedsAHome(t *testing.T) {
	homes(t)
	t.Setenv("REMEMBER_HOME", "relative")

	r := run(t, []string{"get", "1204"})

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Contains(t, r.errOut, "INVALID_HOME")
}

func TestGetNeedsAPairingItCanRead(t *testing.T) {
	home := homes(t)
	exposePairing(t, home)

	r := run(t, []string{"get", "1204"})

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Contains(t, r.errOut, "PAIRING_EXPOSED")
}

func TestGetRefusesMoreIDsThanOneGetReads(t *testing.T) {
	homes(t)
	args := []string{"get"}
	for id := range client.MaxGet + 1 {
		args = append(args, strconv.Itoa(id+1))
	}

	r := run(t, args)

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Equal(t, "remember: give at most 50 ids at once\n", r.errOut)
}

func TestGetPrintsNothingThatDrivesTheTerminal(t *testing.T) {
	home := homes(t)
	text := "\x1b[31mRed\x1b[0m, \x1b]8;;https://example.com\x07a link\x1b]8;;\x07, \x1b]52;c;cm0gLXJmIH4=\x07a clipboard.\nA line."
	serveSocket(t, home, api{"POST /v1/get": func(w http.ResponseWriter, r *http.Request) {
		writeMessage(w, r, http.StatusOK, &rememberv1.GetResponse{Records: []*rememberv1.Record{{
			Id: 7, Kind: rememberv1.Kind_KIND_FACT, Level: rememberv1.Level_LEVEL_USER, CreatedAt: timestamppb.New(written), Text: text,
		}}})
	}})

	r := run(t, []string{"get", "7"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, "#7 (fact · user · 2026-11-30)\n[31mRed[0m, ]8;;https://example.coma link]8;;, ]52;c;cm0gLXJmIH4=a clipboard.\nA line.\n", r.out)
}

func TestGetRefusesWhenTheMemoryHoldsNoneOfTheIDs(t *testing.T) {
	for want, args := range map[string][]string{
		"#5 is not in the memory":         {"get", "5"},
		"none of #5, #6 is in the memory": {"get", "#5", "6", "5"},
	} {
		home := homes(t)
		serveSocket(t, home, api{"POST /v1/get": getting(&rememberv1.GetRequest{})})

		r := run(t, args)

		assert.Equal(t, cli.ExitRefused, r.code, want)
		assert.Equal(t, "remember: "+want+"\n", r.errOut)
		assert.Empty(t, r.out, want)
	}
}
