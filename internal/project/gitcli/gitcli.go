// Package gitcli reads the repositories of the machine through the command line of its git: one
// git, a few milliseconds, per question, and never a command that reads the index. Reading the
// files of a repository directly would be quicker still, but would have to redo what git does to
// find a repository and read its configuration (its includes, its conditional includes, the
// rewrites of URLs, worktrees and git directories apart), which a hook gets wrong at the cost of
// a project.
package gitcli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/pkg/kit/config"
)

// Options say how git runs.
type Options struct {
	// Binary is the git that runs: "git", found on the PATH, when empty.
	Binary string
	// Environ is the environment git runs in: that of the process when nil. The variables that
	// would make git work on another repository, or give settings to one command, are left out of
	// it.
	Environ []string
}

// waitDelay is how long the output of git is waited for once git has exited or ctx is done.
const waitDelay = time.Second

// fatal is the exit code of a git that gave up, outside a repository among others.
const fatal = 128

// redirecting are the variables that make git work on another repository than the one of its
// folder, or look for it elsewhere, or give settings to one command: a hook runs in the shell of
// an agent, whose variables must never lead git away from the folder of the session. The
// configuration of the person, which git reads from their home folder or GIT_CONFIG_GLOBAL, still
// applies, its rewrites of URLs among others.
var redirecting = []string{
	"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY",
	"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE", "GIT_CEILING_DIRECTORIES", "GIT_CONFIG",
	"GIT_CONFIG_COUNT", "GIT_CONFIG_PARAMETERS",
}

// New returns the Repositories of the git found on the PATH, in the environment of the process.
func New() project.Repositories { return NewWith(Options{}) }

// NewWith returns the Repositories of the git that opts say.
func NewWith(opts Options) project.Repositories {
	if opts.Binary == "" {
		opts.Binary = "git"
	}
	if opts.Environ == nil {
		opts.Environ = config.Environ()
	}
	// git writes its messages in English, which tells a folder in no repository apart from a
	// repository git refuses.
	environ := append(environment(opts.Environ), "LC_ALL=C", "GIT_TERMINAL_PROMPT=0")
	return &cli{binary: opts.Binary, environ: environ}
}

type cli struct {
	binary  string
	environ []string
}

func (c *cli) Remotes(ctx context.Context, dir, ceiling string) ([]project.Remote, error) {
	out, err := c.run(ctx, dir, ceiling, "remote", "--verbose")
	if outside(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return fetched(out), nil
}

func (c *cli) Top(ctx context.Context, dir, ceiling string) (string, error) {
	out, err := c.run(ctx, dir, ceiling,
		"rev-parse", "--path-format=absolute", "--is-inside-work-tree", "--git-dir", "--git-common-dir")
	if outside(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != 3 {
		return "", fmt.Errorf("read the git directories of %s in %q", dir, out)
	}
	inside, gitDir, commonDir := lines[0] == "true", filepath.Clean(lines[1]), filepath.Clean(lines[2])
	switch {
	case filepath.Base(commonDir) == ".git":
		// The .git of the main working tree, whichever worktree or subfolder dir is in.
		return filepath.Dir(commonDir), nil
	case inside && gitDir == commonDir:
		// A git directory apart from its working tree, that of a submodule among others: no
		// linked worktree, so the working tree of dir is the main one.
		out, err = c.run(ctx, dir, ceiling, "rev-parse", "--path-format=absolute", "--show-toplevel")
		if err != nil {
			return "", err
		}
		return filepath.Clean(strings.TrimSuffix(string(out), "\n")), nil
	}
	// A bare repository, one of its worktrees, or another layout whose main working tree git
	// does not tell.
	return "", nil
}

// outside tells whether git failed because its folder is in no repository.
func outside(err error) bool {
	exit, ok := errors.AsType[*runError](err)
	return ok && exit.code == fatal && strings.Contains(exit.stderr, "not a git repository")
}

// fetched reads the remotes and the URLs they fetch from in what git remote --verbose prints: a
// line <name>\t<url> (fetch) each, the filter of a partial clone after it, then the lines of the
// URLs they push to, which it leaves out.
func fetched(out []byte) []project.Remote {
	var remotes []project.Remote
	for line := range strings.SplitSeq(string(out), "\n") {
		name, rest, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		if url, _, ok := strings.Cut(rest, " (fetch)"); ok {
			remotes = append(remotes, project.Remote{Name: name, URL: url})
		}
	}
	return remotes
}

// runError is a git that ran and failed.
type runError struct {
	args   []string
	code   int
	stderr string
}

func (e *runError) Error() string {
	return fmt.Sprintf("git %s: exit %d: %s", strings.Join(e.args, " "), e.code, e.stderr)
}

// run runs git in dir, never looking for its repository in ceiling when it is not empty, and
// returns what it printed on its standard output.
func (c *cli) run(ctx context.Context, dir, ceiling string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, c.binary, args...) //nolint:gosec // git, given its arguments as separate words
	cmd.Dir = dir
	cmd.Env = c.environ
	if ceiling != "" {
		cmd.Env = append(slices.Clip(c.environ), "GIT_CEILING_DIRECTORIES="+ceiling)
	}
	cmd.WaitDelay = waitDelay
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err == nil {
		return stdout.Bytes(), nil
	}
	if ctx.Err() != nil {
		// git was killed, or never started: what stopped it is the error.
		return nil, fmt.Errorf("run git %s in %s: %w", strings.Join(args, " "), dir, ctx.Err())
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return nil, &runError{args: args, code: exit.ExitCode(), stderr: strings.TrimSpace(stderr.String())}
	}
	return nil, fmt.Errorf("run git %s in %s: %w", strings.Join(args, " "), dir, err)
}

// environment is environ without the variables that redirect git.
func environment(environ []string) []string {
	return slices.DeleteFunc(slices.Clone(environ), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(redirecting, name) ||
			strings.HasPrefix(name, "GIT_CONFIG_KEY_") || strings.HasPrefix(name, "GIT_CONFIG_VALUE_")
	})
}
