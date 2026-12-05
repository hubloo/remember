// Package claudecode tells the doctor about Claude Code, as an agent on every machine and as the
// program the server runs its models with: where claude is, its version, and whether it can
// authenticate. It runs claude for its version and its login status alone, from / and as quiet as
// a call of the model, and reads nothing of the account but how it authenticates: never an email,
// nor a key.
package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/agent"
	agentclaudecode "github.com/hubloo/remember/internal/agent/claudecode"
	rememberconfig "github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/doctor"
	modelclaude "github.com/hubloo/remember/internal/model/claudecode"
	"github.com/hubloo/remember/pkg/kit/config"
)

// Module gives the doctor Claude Code as an agent and as a provider.
var Module = fx.Module("doctor.claudecode",
	fx.Provide(doctor.AsAgent(NewAgent), doctor.AsProvider(NewProvider)),
)

const (
	// name names Claude Code on the command line, and as a type of provider.
	name = "claude-code"
	// command is the program of Claude Code.
	command = "claude"
	// title is how people name it.
	title = "Claude Code"
	// maxOutput bounds what is kept of what claude prints: its version and its status are a line
	// each.
	maxOutput = 64 << 10
	// waitDelay bounds the wait for what claude prints once it ended or was stopped, which a child
	// it left behind could hold open.
	waitDelay = time.Second
)

var (
	// version is the version claude prints first: 2.1.336 (Claude Code).
	version = regexp.MustCompile(`^\s*([0-9][0-9A-Za-z.+-]{0,31})(\s|$)`)
	// shortWord is a value of claude auth status the doctor passes on as it is: anything else may
	// hold what the account is.
	shortWord = regexp.MustCompile(`^[a-z][a-z_.-]{0,31}$`)
)

type claudeCode struct {
	// installed finds claude where its installers put it, under the home folder it is given first.
	installed func(home string) (string, error)
	// state is the folder where `remember setup` keeps what it changed in the settings of the
	// agents (config.Home.Agents).
	state string
}

// NewAgent returns Claude Code as an agent of the machine, whose setup Remember keeps under home.
func NewAgent(home rememberconfig.Home) doctor.Agent {
	return claudeCode{installed: modelclaude.Installed, state: home.Agents()}
}

// NewProvider returns Claude Code as the type of provider claude-code.
func NewProvider() doctor.Provider {
	return claudeCode{installed: modelclaude.Installed}
}

func (claudeCode) Name() string { return name }

func (claudeCode) Type() string { return name }

func (claudeCode) Title() string { return title }

func (claudeCode) Command() string { return command }

// Find finds claude in the folders of path, or in the PATH of the doctor when path is empty, and
// reads its version with `claude --version`.
func (claudeCode) Find(ctx context.Context, path string) (doctor.Program, error) {
	program, err := find(path)
	if err != nil {
		return doctor.Program{}, err
	}
	return readVersion(ctx, program)
}

// FindInstalled finds the first claude where its installers put it, as the server does, and reads
// its version with `claude --version`.
func (c claudeCode) FindInstalled(ctx context.Context) (doctor.Program, error) {
	home, err := config.Home()
	if err != nil {
		home = ""
	}
	program, err := c.installed(home)
	switch {
	case errors.Is(err, modelclaude.ErrNotInstalled):
		return doctor.Program{}, doctor.ErrNotInstalled
	case err != nil:
		return doctor.Program{}, fmt.Errorf("find %s: %w", command, err)
	}
	return readVersion(ctx, program)
}

// Status reads how Remember stands in the settings of Claude Code the user runs: those of
// CLAUDE_CONFIG_DIR when it is set, else ~/.claude, as `remember setup` changes them. It reads them
// with the record of setup, which names the program setup installed whatever its name; without a
// record, the programs of Remember are known by their name.
func (c claudeCode) Status(ctx context.Context) (agent.Status, error) {
	agents, err := rememberconfig.LoadAgents()
	if err != nil {
		return agent.Status{}, err //nolint:wrapcheck // the error names the variable
	}
	home, err := config.Home()
	if err != nil {
		return agent.Status{}, fmt.Errorf("find the home folder: %w", err)
	}
	folders := agent.Folders{Home: home, Config: agents.ClaudeCode, State: c.state}
	return agentclaudecode.New(folders).Status(ctx) //nolint:wrapcheck // the status names its files
}

// readVersion returns program with the version `claude --version` prints.
func readVersion(ctx context.Context, program string) (doctor.Program, error) {
	out, err := run(ctx, program, environment(doctor.Start{}), "--version")
	if err != nil {
		return doctor.Program{}, fmt.Errorf("run %s --version: %w", program, err)
	}
	found := doctor.Program{Path: program}
	if m := version.FindSubmatch(out); m != nil {
		found.Version = string(m[1])
	}
	return found, nil
}

// find returns the first claude of the folders of path, or of the PATH of the doctor when path is
// empty: doctor.ErrNotInstalled when none holds one.
func find(path string) (string, error) {
	if path == "" {
		program, err := exec.LookPath(command)
		if errors.Is(err, exec.ErrNotFound) {
			return "", doctor.ErrNotInstalled
		}
		if err != nil {
			return "", fmt.Errorf("find %s: %w", command, err)
		}
		return program, nil
	}
	for _, dir := range filepath.SplitList(path) {
		// A folder of the PATH that is not absolute names nothing for a server, whose current
		// folder is none of the user's.
		if !filepath.IsAbs(dir) {
			continue
		}
		if program := filepath.Join(dir, command); executable(program) {
			return program, nil
		}
	}
	return "", doctor.ErrNotInstalled
}

// executable tells whether path is a file someone may run, its links followed.
func executable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

// status is what claude auth status prints of the login: the fields the doctor reads, none that
// says who the account is.
type status struct {
	// LoggedIn is nil from a claude whose status lacks it.
	LoggedIn    *bool  `json:"loggedIn"`
	AuthMethod  string `json:"authMethod"`
	APIProvider string `json:"apiProvider"`
}

// Login asks `claude auth status --json` whether claude can authenticate, logged in to an account
// or given an API key, or through the credentials of another API provider, which it does not
// check.
func (claudeCode) Login(ctx context.Context, program doctor.Program, start doctor.Start) (doctor.Login, error) {
	// claude auth status exits with 1 when it is not logged in, after printing its status.
	out, runErr := run(ctx, program.Path, environment(start), "auth", "status", "--json")
	var s status
	if err := json.Unmarshal(out, &s); err != nil {
		if runErr != nil {
			return doctor.Login{}, fmt.Errorf("run %s auth status: %w", command, runErr)
		}
		return doctor.Login{}, fmt.Errorf("%s auth status printed no status: run `%s update`", command, command)
	}
	switch {
	case s.LoggedIn == nil:
		return doctor.Login{}, fmt.Errorf("%s auth status says nothing of the login: run `%s update`", command, command)
	case *s.LoggedIn:
		return doctor.Login{LoggedIn: true, Method: word(s.AuthMethod)}, nil
	case s.APIProvider != "" && s.APIProvider != "firstParty":
		return doctor.Login{LoggedIn: true, Method: word(s.APIProvider)}, nil
	}
	return doctor.Login{}, nil
}

// word returns value when it is a short lowercase word, empty otherwise.
func word(value string) string {
	if shortWord.MatchString(value) {
		return value
	}
	return ""
}

// environment is the environment claude runs in for the doctor, as a call of the model is: the one
// of the doctor, quiet, and outside any session of Claude Code. For a server the session starts,
// with the PATH it starts with, and without the credentials and the providers the shell of the
// doctor may set, which its definition never gives it.
func environment(start doctor.Start) []string {
	set := modelclaude.QuietVariables()
	drop := modelclaude.SessionVariables()
	if start.WithSession {
		drop = append(drop, modelclaude.CredentialVariables()...)
		if start.Path != "" {
			set["PATH"] = start.Path
		}
	}
	environ := config.Environ()
	env := make([]string, 0, len(environ)+len(set))
	for _, entry := range environ {
		name, _, _ := strings.Cut(entry, "=")
		if _, replaced := set[name]; !replaced && !slices.Contains(drop, name) {
			env = append(env, entry)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(set)) {
		env = append(env, name+"="+set[name])
	}
	return env
}

// run runs program with args in env, from /, and returns the beginning of what it printed on its
// standard output; its standard error is left out, which may say who the account is. The folder of
// the doctor could be a project, whose settings would change what claude says.
func run(ctx context.Context, program string, env []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, program, args...) //nolint:gosec // the claude Find found, with arguments of this package
	cmd.Env = env
	cmd.Dir = "/"
	out := &capped{limit: maxOutput}
	cmd.Stdout = out
	cmd.WaitDelay = waitDelay
	err := cmd.Run()
	return out.Bytes(), err //nolint:wrapcheck // the caller says what it ran
}

// capped keeps the first limit bytes written to it, and takes the rest without keeping it.
type capped struct {
	bytes.Buffer
	limit int
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.limit - c.Len(); room > 0 {
		_, _ = c.Buffer.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}
