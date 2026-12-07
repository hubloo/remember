package doctor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/hubloo/remember/internal/config"
)

// fixHome is how to give Remember a home folder it can live in.
const fixHome = "set REMEMBER_HOME to an absolute path, or unset it for ~/.remember"

// homeCheck looks at the home folder of Remember: its path, and that it is a folder for its owner
// alone.
type homeCheck struct {
	home config.Home
	// err is why the home folder could not be read from the environment.
	err error
}

// NewHomeCheck returns the check of the home folder home; err is why it could not be loaded, which
// the check reports in its stead.
func NewHomeCheck(home config.Home, err error) Check {
	return homeCheck{home: home, err: err}
}

func (homeCheck) Name() string { return "home" }

func (c homeCheck) Run(context.Context) Result {
	err := c.err
	if err == nil {
		err = c.home.Check()
	}
	if err != nil {
		return Fail(err.Error(), fixHome)
	}
	info, err := os.Stat(c.home.Dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		fix := "run `remember install` to make this machine the server, or `remember join <code>` to pair it with one"
		if c.home.CheckSocket() != nil {
			// No server listens at a home whose socket does not fit: the install would refuse it.
			fix = "run `remember join <code>` to pair this machine with your server"
		}
		return Warn(c.home.Dir+" does not exist yet: nothing of Remember is on this machine", fix)
	case err != nil:
		return Fail(fmt.Sprintf("%s cannot be read: %v", c.home.Dir, err), "make sure your account can open "+c.home.Dir+" and the folders above it")
	case !info.IsDir():
		return Fail(c.home.Dir+" is not a folder", "move it away, then run the doctor again")
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		return Fail(fmt.Sprintf("%s has the mode %04o, where only its owner may open it (0700)", c.home.Dir, perm),
			"run `chmod 700 "+c.home.Dir+"`")
	}
	return OK(c.home.Dir + ", for its owner alone")
}
