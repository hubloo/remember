package doctor_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/doctor"
)

// writeDatabase writes a database of size bytes in home, readable by its owner alone.
func writeDatabase(t *testing.T, home config.Home, size int) {
	t.Helper()
	require.NoError(t, os.WriteFile(home.Database(), make([]byte, size), 0o600))
}

func TestDatabaseCheckPassesADatabaseForItsOwnerAlone(t *testing.T) {
	t.Parallel()
	for size, says := range map[int]string{100: "100 B", 3 << 10: "3.0 KB", 5<<20 + 1<<19: "5.5 MB"} {
		home := newHome(t)
		writeDatabase(t, home, size)
		require.NoError(t, os.WriteFile(home.Database()+"-wal", nil, 0o600))
		check := doctor.NewDatabaseCheck(home)

		result := check.Run(t.Context())

		assert.Equal(t, "database", check.Name())
		assert.Equal(t, doctor.OK(home.Database()+", "+says+", for its owner alone"), result)
	}
}

func TestDatabaseCheckFailsADatabaseOthersCanRead(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	writeDatabase(t, home, 10)
	require.NoError(t, os.Chmod(home.Database(), 0o644))

	result := doctor.NewDatabaseCheck(home).Run(t.Context())

	assert.Equal(t, doctor.Fail(home.Database()+" has the mode 0644, open to others than its owner (0600)",
		"run `chmod 600 "+home.Database()+"`"), result)
}

func TestDatabaseCheckFailsAJournalOthersCanRead(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	writeDatabase(t, home, 10)
	require.NoError(t, os.WriteFile(home.Database()+"-shm", nil, 0o640))
	require.NoError(t, os.Chmod(home.Database()+"-shm", 0o640))

	result := doctor.NewDatabaseCheck(home).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Equal(t, "run `chmod 600 "+home.Database()+"-shm`", result.Fix)
}

func TestDatabaseCheckFailsAFolderOthersCanOpen(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	writeDatabase(t, home, 10)
	require.NoError(t, os.Chmod(home.ServerDir(), 0o750))

	result := doctor.NewDatabaseCheck(home).Run(t.Context())

	assert.Equal(t, doctor.Fail(home.ServerDir()+" has the mode 0750, open to others than its owner (0700)",
		"run `chmod 700 "+home.ServerDir()+"`"), result)
}

func TestDatabaseCheckPassesAStricterMode(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	writeDatabase(t, home, 10)
	require.NoError(t, os.Chmod(home.Database(), 0o400))

	result := doctor.NewDatabaseCheck(home).Run(t.Context())

	assert.Equal(t, doctor.StatusOK, result.Status)
}

func TestDatabaseCheckFailsWithoutADatabase(t *testing.T) {
	t.Parallel()
	home := newHome(t)

	result := doctor.NewDatabaseCheck(home).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Equal(t, home.Database()+" does not exist: the server keeps no memory on this machine", result.Finding)
}

func TestDatabaseCheckFailsAFolderItCannotRead(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	writeDatabase(t, home, 10)
	require.NoError(t, os.Chmod(home.ServerDir(), 0o000))
	t.Cleanup(func() { _ = os.Chmod(home.ServerDir(), 0o700) })

	result := doctor.NewDatabaseCheck(home).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Contains(t, result.Finding, "cannot be read")
}
