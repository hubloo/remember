package doctor_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/client"
	clientmocks "github.com/hubloo/remember/internal/client/mocks"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/doctor"
	"github.com/hubloo/remember/internal/keystore"
	keystorefile "github.com/hubloo/remember/internal/keystore/file"
	keymocks "github.com/hubloo/remember/internal/keystore/mocks"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// answering is a client whose server answers its version with version and apis, or err.
func answering(t *testing.T, version string, apis []string, err error) func() (client.Client, error) {
	t.Helper()
	c := clientmocks.NewClient(t)
	c.EXPECT().GetVersion(mock.Anything, mock.Anything).RunAndReturn(
		func(ctx context.Context, _ *rememberv1.GetVersionRequest) (*rememberv1.GetVersionResponse, error) {
			deadline, ok := ctx.Deadline()
			assert.True(t, ok, "a call with a deadline")
			assert.WithinDuration(t, time.Now().Add(5*time.Second), deadline, time.Second)
			if err != nil {
				return nil, err
			}
			return &rememberv1.GetVersionResponse{Version: version, ApiVersions: apis}, nil
		})
	return func() (client.Client, error) { return c, nil }
}

func TestServerCheckPassesAServerOfTheAPIOfThisRemember(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	pair(t, home, time.Time{})
	check := doctor.NewServerCheckWith(home, answering(t, "0.3.0", []string{"v1"}, nil))

	result := check.Run(t.Context())

	assert.Equal(t, "server", check.Name())
	assert.Equal(t, doctor.OK("the server at https://memory.example.com:7444 answers: remember 0.3.0, the api v1"), result)
}

func TestServerCheckAsksTheServerOfThisMachineWithoutAPairing(t *testing.T) {
	t.Parallel()

	result := doctor.NewServerCheckWith(newHome(t), answering(t, "0.3.0", []string{"v0", "v1"}, nil)).Run(t.Context())

	assert.Equal(t, doctor.OK("the server of this machine answers: remember 0.3.0, the api v1"), result)
}

func TestServerCheckFailsAServerOfAnotherAPI(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	pair(t, home, time.Time{})

	result := doctor.NewServerCheckWith(home, answering(t, "9.0.0", []string{"v2"}, nil)).Run(t.Context())

	assert.Equal(t, doctor.Fail("the server at https://memory.example.com:7444, remember 9.0.0, serves the api v2, and this remember speaks v1",
		"update the older one: `go install github.com/hubloo/remember@latest`, then `remember install` again on the server"), result)
}

func TestServerCheckFailsAServerOfNoAPI(t *testing.T) {
	t.Parallel()

	result := doctor.NewServerCheckWith(newHome(t), answering(t, "", nil, nil)).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Contains(t, result.Finding, "serves the api none")
}

func TestServerCheckFailsAServerWithoutThePinnedKey(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	pair(t, home, time.Time{})
	err := fmt.Errorf("GET /v1/version: the server does not hold the key this machine pinned when it joined: %w", transport.ErrUnpinnedServer)

	result := doctor.NewServerCheckWith(home, answering(t, "", nil, err)).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Equal(t, "the server at https://memory.example.com:7444 does not hold the key this machine pinned when it joined: "+
		"it is not the server this machine joined", result.Finding)
	assert.Contains(t, result.Fix, "remember join <code>")
}

func TestServerCheckFailsASocketServedByAnotherUser(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	err := fmt.Errorf("%w: the socket of the server is served by the user 502, and remember runs as 501", client.ErrForeignServer)

	result := doctor.NewServerCheckWith(home, answering(t, "", nil, err)).Run(t.Context())

	assert.Equal(t, doctor.Fail(err.Error(), "stop the server of the other user, and keep the home folder of Remember, "+home.Dir+", to yourself"), result)
}

func TestServerCheckFailsAServerThatRefusesTheMachine(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	pair(t, home, time.Time{})
	err := fmt.Errorf("GET /v1/version: %w", &client.Error{Status: http.StatusUnauthorized, Code: "UNAUTHENTICATED"})

	result := doctor.NewServerCheckWith(home, answering(t, "", nil, err)).Run(t.Context())

	assert.Equal(t, doctor.Fail("the server at https://memory.example.com:7444 refuses the key of this machine: it no longer knows the machine",
		"join the server again: `remember join <code>`, with a code `remember pair` makes on the server"), result)
}

func TestServerCheckFailsAServerItCannotReach(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	pair(t, home, time.Time{})
	err := fmt.Errorf("GET /v1/version: %w: dial: connection refused", client.ErrUnreachable)

	result := doctor.NewServerCheckWith(home, answering(t, "", nil, err)).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Equal(t, "the server at https://memory.example.com:7444 cannot be reached: "+err.Error(), result.Finding)
	assert.Contains(t, result.Fix, "that this machine reaches https://memory.example.com:7444")
}

func TestServerCheckFailsAServerThatDoesNotAnswerInTime(t *testing.T) {
	t.Parallel()
	err := fmt.Errorf("GET /v1/version: no answer: %w", context.DeadlineExceeded)

	result := doctor.NewServerCheckWith(newHome(t), answering(t, "", nil, err)).Run(t.Context())

	assert.Equal(t, doctor.Fail("the server of this machine does not answer within 5s",
		"start it: `remember install`; or join yours: `remember join <code>`"), result)
}

func TestServerCheckFailsAnErrorOfTheServer(t *testing.T) {
	t.Parallel()
	err := &client.Error{Status: http.StatusInternalServerError, Code: "INTERNAL"}

	result := doctor.NewServerCheckWith(newHome(t), answering(t, "", nil, err)).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Equal(t, "the server of this machine answers an error: INTERNAL (500)", result.Finding)
}

func TestServerCheckFailsAClientItCannotMake(t *testing.T) {
	t.Parallel()

	result := doctor.NewServerCheckWith(newHome(t), func() (client.Client, error) {
		return nil, errors.New("INVALID_PAIRING")
	}).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Equal(t, "the client of the server of this machine cannot be made: INVALID_PAIRING", result.Finding)
}

func TestServerCheckFailsAHomeWithoutAPairingWhoseSocketDoesNotFit(t *testing.T) {
	t.Parallel()
	home := config.Home{Dir: filepath.Join(shortDir(t), strings.Repeat("r", config.MaxSocketPath))}
	require.NoError(t, home.Ensure())

	result := doctor.NewServerCheck(home, keymocks.NewKeyStore(t)).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Contains(t, result.Finding, "INVALID_HOME")
	assert.Contains(t, result.Fix, "`remember join <code>`")
	assert.Contains(t, result.Fix, "REMEMBER_HOME")
}

func TestServerCheckWaitsForAPairingItCanRead(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	require.NoError(t, os.WriteFile(filepath.Join(home.ClientDir(), client.PairingFile), []byte("{"), 0o600))

	result := doctor.NewServerCheckWith(home, func() (client.Client, error) {
		t.Error("no client without a pairing")
		return nil, nil
	}).Run(t.Context())

	assert.Equal(t, doctor.Fail("the server is not reached without a pairing this machine can read", "fix the pairing first"), result)
}

func TestServerCheckReachesTheSocketOfTheServerOfThisMachine(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", home.Socket())
	require.NoError(t, err)
	server := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"0.3.0","api_versions":["v1"]}`))
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })

	result := doctor.NewServerCheck(home, keymocks.NewKeyStore(t)).Run(t.Context())

	assert.Equal(t, doctor.OK("the server of this machine answers: remember 0.3.0, the api v1"), result)
}

func TestServerCheckFailsAMachineWithoutItsKey(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	pair(t, home, time.Time{})
	err := fmt.Errorf("GET /v1/version: %s/key.pem is not there: %w", home.ClientDir(), keystore.ErrNoKey)

	result := doctor.NewServerCheckWith(home, answering(t, "", nil, err)).Run(t.Context())

	assert.Equal(t, doctor.Fail("the key of this machine is missing: the server knows the machine by it",
		"join the server again: `remember join <code>`, with a code `remember pair` makes on the server"), result)
}

func TestServerCheckFailsAKeyOpenToOthers(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	pair(t, home, time.Time{})
	err := fmt.Errorf("GET /v1/version: key.pem has the mode 0644: %w", keystore.ErrKeyExposed)

	result := doctor.NewServerCheckWith(home, answering(t, "", nil, err)).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Contains(t, result.Finding, "KEY_EXPOSED")
	assert.Contains(t, result.Fix, "`chmod 700 "+home.ClientDir()+"`")
}

func TestServerCheckFailsAKeyItCannotRead(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	pair(t, home, time.Time{})
	err := fmt.Errorf("GET /v1/version: key.pem holds no PEM private key: %w", keystore.ErrInvalidKey)

	result := doctor.NewServerCheckWith(home, answering(t, "", nil, err)).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Contains(t, result.Finding, "the key of this machine cannot be read")
}

func TestServerCheckMakesNoKeyForAPairedMachineWithoutOne(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	pair(t, home, time.Time{})
	before := snapshot(t, home.Dir)

	result := doctor.NewServerCheck(home, keystorefile.NewReadOnly(home.ClientDir())).Run(t.Context())

	assert.Equal(t, "the key of this machine is missing: the server knows the machine by it", result.Finding)
	assert.Equal(t, before, snapshot(t, home.Dir), "the doctor changes nothing")
}

// snapshot returns the files and folders under dir, by their path, with their modes and contents.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	require.NoError(t, filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		content := ""
		if entry.Type().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			content = string(data)
		}
		files[path] = info.Mode().String() + " " + content
		return nil
	}))
	return files
}
