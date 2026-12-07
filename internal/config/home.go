package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hubloo/remember/pkg/kit/config"
)

// ErrInvalidHome is returned for a home folder that is not absolute, or, where the socket of the
// server is used, too long for that socket to fit a Unix socket path.
var ErrInvalidHome = errors.New("INVALID_HOME")

// MaxSocketPath is the longest path of a Unix socket macOS takes, in bytes: its address holds 104,
// the terminating zero included.
const MaxSocketPath = 103

// Home is the home folder of Remember: everything the server and the client keep lives under it,
// readable by its owner alone.
type Home struct {
	// Dir is the folder, an absolute path.
	Dir string
}

// homeEnvironment is the variable of the home folder.
type homeEnvironment struct {
	Home string `env:"REMEMBER_HOME"`
}

// LoadHome reads the home folder from REMEMBER_HOME, ~/.remember when it is empty, and refuses one
// Check refuses. It creates nothing: Ensure does, for the first command that keeps something there.
func LoadHome() (Home, error) {
	env, err := config.Load[homeEnvironment]()
	if err != nil {
		return Home{}, err
	}
	return homeAt(env.Home)
}

// homeAt is the home folder at dir, ~/.remember when dir is empty, refused when Check refuses it.
func homeAt(dir string) (Home, error) {
	if dir == "" {
		user, err := config.Home()
		if err != nil {
			return Home{}, err
		}
		dir = filepath.Join(user, ".remember")
	}
	home := Home{Dir: filepath.Clean(dir)}
	if err := home.Check(); err != nil {
		return Home{}, err
	}
	return home, nil
}

// Check refuses a home folder that is not an absolute path. It takes a home of any length: a client
// paired with a server over the network never opens the socket, and CheckSocket refuses a socket
// too long only where it is used.
func (h Home) Check() error {
	if !filepath.IsAbs(h.Dir) {
		return fmt.Errorf("%w: the home folder %q is not an absolute path (REMEMBER_HOME)", ErrInvalidHome, h.Dir)
	}
	return nil
}

// CheckSocket refuses a home folder whose socket is longer than MaxSocketPath, which no process
// can listen on nor dial: the server listens on it, and its administration and a client paired
// with no server dial it, each refusing such a home before it makes anything.
func (h Home) CheckSocket() error {
	if socket := h.Socket(); len(socket) > MaxSocketPath {
		return fmt.Errorf("%w: the socket of the home folder %q, %s, is %d bytes long, more than the %d of a Unix socket: choose a shorter REMEMBER_HOME, or, for a client, join a server over the network with `remember join <code>`",
			ErrInvalidHome, h.Dir, socket, len(socket), MaxSocketPath)
	}
	return nil
}

// Ensure creates the home folder, readable by its owner alone, and narrows to its owner one that
// exists with a wider mode: the memory, the keys and the pairing of a machine live under it.
// Loading the configuration never creates it.
func (h Home) Ensure() error {
	if err := h.Check(); err != nil {
		return err
	}
	if err := os.MkdirAll(h.Dir, 0o700); err != nil {
		return fmt.Errorf("create the home folder: %w", err)
	}
	info, err := os.Stat(h.Dir)
	if err != nil {
		return fmt.Errorf("read the home folder: %w", err)
	}
	if info.Mode().Perm() == 0o700 {
		return nil
	}
	if err := os.Chmod(h.Dir, 0o700); err != nil { //nolint:gosec // a folder, which its owner must open
		return fmt.Errorf("narrow the home folder to its owner: %w", err)
	}
	return nil
}

// ConfigFile is the configuration of the server, optional.
func (h Home) ConfigFile() string {
	return filepath.Join(h.Dir, "config.yaml")
}

// ServerDir is the folder of what the server keeps.
func (h Home) ServerDir() string {
	return filepath.Join(h.Dir, "server")
}

// Database is the memory of every person of the server.
func (h Home) Database() string {
	return filepath.Join(h.ServerDir(), "remember.db")
}

// Socket is the Unix socket of the administration and of the clients of the server's own account.
func (h Home) Socket() string {
	return filepath.Join(h.ServerDir(), "remember.sock")
}

// ServerKey is the key that seals the secrets of the server, readable by its owner alone.
func (h Home) ServerKey() string {
	return filepath.Join(h.ServerDir(), "key")
}

// Secrets is the folder of the keys of the providers, sealed with ServerKey.
func (h Home) Secrets() string {
	return filepath.Join(h.ServerDir(), "secrets")
}

// TLS is the folder of the certificate of the server, in mtls.
func (h Home) TLS() string {
	return filepath.Join(h.ServerDir(), "tls")
}

// Downloads is the folder of the runtime and the models the server fetched, each checked against
// its pin.
func (h Home) Downloads() string {
	return filepath.Join(h.ServerDir(), "downloads")
}

// ServerLog is the log of the server.
func (h Home) ServerLog() string {
	return filepath.Join(h.ServerDir(), "remember.log")
}

// ServerLock is the file the running server holds locked, so that two servers never share the
// home folder: its database, its socket and its keys.
func (h Home) ServerLock() string {
	return filepath.Join(h.ServerDir(), "remember.lock")
}

// ClientDir is the folder of the pairing of this machine: the server, its pinned key and the key
// of the machine, readable by its owner alone.
func (h Home) ClientDir() string {
	return filepath.Join(h.Dir, "client")
}

// Recaps is the folder of the last recap of each project.
func (h Home) Recaps() string {
	return filepath.Join(h.ClientDir(), "recaps")
}

// Queue is the folder of the queue of each session, kept until the server confirms it.
func (h Home) Queue() string {
	return filepath.Join(h.ClientDir(), "queue")
}

// HooksLog is the log of the hooks.
func (h Home) HooksLog() string {
	return filepath.Join(h.ClientDir(), "hooks.log")
}

// Agents is the folder where each agent keeps what `remember setup` changed in its settings, for
// `remember setup --remove` to put it back.
func (h Home) Agents() string {
	return filepath.Join(h.ClientDir(), "agents")
}
