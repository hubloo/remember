// Package autostart starts the server with the session of its account: at each login, and again
// whenever it exits with an error, so that the machines always find it.
package autostart

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// The domain errors of autostart.
var (
	// ErrInvalid is returned for a Server the session could not run.
	ErrInvalid = errors.New("INVALID_SERVER")
	// ErrMalformed is returned for a definition of the server an Autostart cannot read back:
	// installing again writes it anew.
	ErrMalformed = errors.New("MALFORMED_DEFINITION")
	// ErrUnsupported is returned on a system no Autostart knows how to start the server on.
	ErrUnsupported = errors.New("UNSUPPORTED_SYSTEM")
)

// The variables of the environment of the server an install writes into its definition
// (docs/conventions/config.md).
const (
	envHome      = "REMEMBER_HOME"
	envNetwork   = "REMEMBER_NETWORK"
	envAddress   = "REMEMBER_ADDRESS"
	envPublicURL = "REMEMBER_PUBLIC_URL"
	envPath      = "PATH"
)

var (
	// goRunWork names the folder go run builds a program in, and deletes when it exits.
	goRunWork = regexp.MustCompile(`^go-build[0-9]+$`)
	// goCacheEntry names the folder of a program go run keeps in the build cache, which go trims.
	goCacheEntry = regexp.MustCompile(`^[0-9a-f]{64}-d$`)
)

// Server is the server that starts with the session: `<Program> serve`, with the environment the
// install was given.
type Server struct {
	// Program is the remember to run: an absolute path, where go install put it, its links not
	// resolved. An update writes a new file at the same path, which the next start of the server
	// runs.
	Program string
	// Home is the home folder of remember, REMEMBER_HOME of the server: an absolute path, since
	// what starts the session knows no current folder.
	Home string
	// Network, Address and PublicURL are REMEMBER_NETWORK, REMEMBER_ADDRESS and
	// REMEMBER_PUBLIC_URL of the server; empty leaves the variable out, for the configuration file
	// or its default to decide.
	Network   string
	Address   string
	PublicURL string
	// Path is the PATH of the server: the one of the shell that ran the install, which the caller
	// gives. launchd starts a job with /usr/bin:/bin:/usr/sbin:/sbin alone, and the server runs
	// claude for its models, which lives elsewhere. Empty leaves the PATH to the session.
	Path string
}

// Check refuses a Server the session could not run: a value that holds a control character, which
// the definition of the server cannot carry; a program or a home that is not an absolute path; a
// program that is not an executable file; or one go run built, which go deletes, from its work
// folder when it exits, or from its build cache when it trims it.
func (s Server) Check() error {
	for _, value := range []struct{ name, text string }{
		{"program", s.Program},
		{"home folder", s.Home},
		{"network", s.Network},
		{"address", s.Address},
		{"public URL", s.PublicURL},
		{"PATH", s.Path},
	} {
		if strings.ContainsFunc(value.text, unicode.IsControl) {
			return fmt.Errorf("%w: the %s %q holds a control character", ErrInvalid, value.name, value.text)
		}
	}
	if !filepath.IsAbs(s.Program) {
		return fmt.Errorf("%w: the program %q is not an absolute path", ErrInvalid, s.Program)
	}
	if !filepath.IsAbs(s.Home) {
		return fmt.Errorf("%w: the home folder %q is not an absolute path", ErrInvalid, s.Home)
	}
	info, err := os.Stat(s.Program)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf("%w: the program %s is not an executable file", ErrInvalid, s.Program)
	}
	if builtByGoRun(s.Program) {
		return fmt.Errorf("%w: the program %s was built by go run, which deletes it: "+
			"install it with go install first", ErrInvalid, s.Program)
	}
	return nil
}

// builtByGoRun tells whether program lies where go run puts what it builds: in a work folder
// go-build<digits>, or in the build cache, as <2 hex>/<64 hex>-d/<name>, the 2 hex the first two of
// the 64.
func builtByGoRun(program string) bool {
	entry := filepath.Base(filepath.Dir(program))
	if goCacheEntry.MatchString(entry) && filepath.Base(filepath.Dir(filepath.Dir(program))) == entry[:2] {
		return true
	}
	for dir := filepath.Dir(program); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if goRunWork.MatchString(filepath.Base(dir)) {
			return true
		}
	}
	return false
}

// Log is the file the session appends what the server writes on its stdout and its stderr to:
// server/remember.log in its home folder, where the server logs, so that an error before its
// logger is set up lands there too.
func (s Server) Log() string {
	return filepath.Join(s.Home, "server", "remember.log")
}

// Environment is the environment the server runs with: REMEMBER_HOME, and each variable of its
// network and the PATH the install was given.
func (s Server) Environment() map[string]string {
	env := map[string]string{envHome: s.Home}
	for name, value := range map[string]string{
		envNetwork: s.Network, envAddress: s.Address, envPublicURL: s.PublicURL, envPath: s.Path,
	} {
		if value != "" {
			env[name] = value
		}
	}
	return env
}

// ServerOf is the Server that runs program with env, as an Autostart reads back what it wrote: the
// variables Environment writes, the others ignored.
func ServerOf(program string, env map[string]string) Server {
	return Server{
		Program:   program,
		Home:      env[envHome],
		Network:   env[envNetwork],
		Address:   env[envAddress],
		PublicURL: env[envPublicURL],
		Path:      env[envPath],
	}
}

// State is how the server stands with the session of its account.
type State struct {
	// Installed tells whether the server starts with each session.
	Installed bool
	// Server is the server installed; zero when none is.
	Server Server
	// Path is the PATH the server starts with: the one of Server, or the one the session gives a
	// server whose definition sets none; empty when none is installed.
	Path string
	// Loaded tells whether the session holds the server now: it runs; or it exited with an error,
	// and the session starts it again; or it exited cleanly, and it stays stopped until the next
	// login or install.
	Loaded bool
	// Session names the session that holds the server, as the system does, such as gui/501 on
	// macOS; empty while none holds it.
	Session string
	// Background tells whether that session is the background one of the account, which it gets
	// without a graphical session, as on a headless Mac reached over ssh: the server runs, but
	// after a restart it runs again only once the account logs in. Installed again from a login at
	// the screen, it starts with the graphical session.
	Background bool
	// Running tells whether the server runs, and PID is its process then.
	Running bool
	PID     int
}

// Autostart starts the server with the session of its account.
type Autostart interface {
	// Install makes the server start with the session now and at each login, and start again
	// whenever it exits with an error. It replaces what an earlier Install set, stopping the
	// server that one started, and creates the folder of the log of the server. An account without
	// a graphical session gets the server in its background session (State.Background).
	Install(ctx context.Context, server Server) error
	// Uninstall stops the server Install started and undoes Install; nothing to undo is not an
	// error.
	Uninstall(ctx context.Context) error
	// State says how the server stands with the session.
	State(ctx context.Context) (State, error)
	// Where names what Install writes, for the messages; empty where it writes nothing.
	Where() string
}
