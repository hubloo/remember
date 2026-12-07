package doctor_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/doctor"
)

// shortDir is a temporary folder short enough for the socket of a home inside it, which the
// temporary folders of macOS are not, removed when the test ends.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "doctor-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// newHome returns a home folder for its owner alone, with its server and client folders.
func newHome(t *testing.T) config.Home {
	t.Helper()
	home := config.Home{Dir: filepath.Join(shortDir(t), "home")}
	require.NoError(t, home.Ensure())
	require.NoError(t, os.MkdirAll(home.ServerDir(), 0o700))
	require.NoError(t, os.MkdirAll(home.ClientDir(), 0o700))
	return home
}

// longDir is the folder of a home whose socket does not fit a Unix socket, as a host keeps the home
// of each of its people deep in its own folder, removed when the test ends.
func longDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(shortDir(t), strings.Repeat("r", config.MaxSocketPath))
	require.Error(t, config.Home{Dir: dir}.CheckSocket())
	return dir
}

// longHome returns a home folder whose socket does not fit, for its owner alone, with its server
// and client folders.
func longHome(t *testing.T) config.Home {
	t.Helper()
	home := config.Home{Dir: longDir(t)}
	require.NoError(t, home.Ensure())
	require.NoError(t, os.MkdirAll(home.ServerDir(), 0o700))
	require.NoError(t, os.MkdirAll(home.ClientDir(), 0o700))
	return home
}

func TestHomeCheckPassesAHomeForItsOwnerAlone(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	check := doctor.NewHomeCheck(home, nil)

	result := check.Run(t.Context())

	assert.Equal(t, "home", check.Name())
	assert.Equal(t, doctor.OK(home.Dir+", for its owner alone"), result)
}

func TestHomeCheckFailsAHomeOthersCanOpen(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	require.NoError(t, os.Chmod(home.Dir, 0o755))

	result := doctor.NewHomeCheck(home, nil).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Contains(t, result.Finding, "has the mode 0755")
	assert.Equal(t, "run `chmod 700 "+home.Dir+"`", result.Fix)
}

func TestHomeCheckWarnsOfAHomeNotMadeYet(t *testing.T) {
	t.Parallel()
	home := config.Home{Dir: filepath.Join(shortDir(t), "none")}

	result := doctor.NewHomeCheck(home, nil).Run(t.Context())

	assert.Equal(t, doctor.StatusWarn, result.Status)
	assert.Contains(t, result.Finding, "does not exist yet")
	assert.Contains(t, result.Fix, "remember install")
	assert.Contains(t, result.Fix, "remember join")
}

func TestHomeCheckWarnsOfAHomeWhoseSocketDoesNotFitNotMadeYetWithoutTheInstall(t *testing.T) {
	t.Parallel()
	home := config.Home{Dir: longDir(t)}

	result := doctor.NewHomeCheck(home, nil).Run(t.Context())

	assert.Equal(t, doctor.StatusWarn, result.Status)
	assert.Contains(t, result.Finding, "does not exist yet")
	assert.Contains(t, result.Fix, "remember join <code>")
	assert.NotContains(t, result.Fix, "remember install", "the install refuses the home")
}

func TestHomeCheckFailsAHomeThatIsAFile(t *testing.T) {
	t.Parallel()
	home := config.Home{Dir: filepath.Join(shortDir(t), "file")}
	require.NoError(t, os.WriteFile(home.Dir, nil, 0o600))

	result := doctor.NewHomeCheck(home, nil).Run(t.Context())

	assert.Equal(t, doctor.Fail(home.Dir+" is not a folder", "move it away, then run the doctor again"), result)
}

func TestHomeCheckFailsAHomeItCannotReach(t *testing.T) {
	t.Parallel()
	parent := shortDir(t)
	home := config.Home{Dir: filepath.Join(parent, "file", "home")}
	require.NoError(t, os.WriteFile(filepath.Join(parent, "file"), nil, 0o600))

	result := doctor.NewHomeCheck(home, nil).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Contains(t, result.Finding, "cannot be read")
	assert.Contains(t, result.Fix, home.Dir)
}

func TestHomeCheckReportsAHomeTheEnvironmentRefuses(t *testing.T) {
	t.Parallel()

	result := doctor.NewHomeCheck(config.Home{}, config.ErrInvalidHome).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Equal(t, "INVALID_HOME", result.Finding)
	assert.Contains(t, result.Fix, "REMEMBER_HOME")
}

func TestHomeCheckPassesAHomeOfAnyLength(t *testing.T) {
	t.Parallel()
	home := longHome(t)

	result := doctor.NewHomeCheck(home, nil).Run(t.Context())

	assert.Equal(t, doctor.OK(home.Dir+", for its owner alone"), result, "a home paired over the network never opens the socket")
}
