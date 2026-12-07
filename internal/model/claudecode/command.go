package claudecode

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/hubloo/remember/internal/credential"
	"github.com/hubloo/remember/internal/model"
	kitconfig "github.com/hubloo/remember/pkg/kit/config"
)

// callSettings are the settings a call lays over those of the account, which win over them: no
// hook runs, whichever the account declared, and nothing is read, run or fetched for the prompt.
// Claude Code reads the file a prompt names after an @, or lists its folder, into the request even
// without a tool: denying Read stops it, and a deny wins over whatever the account allows. Env
// holds the variables the call sets, which the env of the account's settings would otherwise
// replace: Claude Code lays the env of its settings over its environment. EffortLevel is the effort
// of the call, over the account's. APIKeyHelper gives claude the key of the provider, when it has
// one.
type callSettings struct {
	DisableAllHooks bool              `json:"disableAllHooks"`
	Permissions     callPermissions   `json:"permissions"`
	EffortLevel     string            `json:"effortLevel,omitempty"`
	APIKeyHelper    string            `json:"apiKeyHelper,omitempty"`
	Env             map[string]string `json:"env"`
}

type callPermissions struct {
	Deny []string `json:"deny"`
}

// denied are the tools a call denies, whatever the account allows.
var denied = []string{"Read", "Edit", "Write", "Bash", "WebFetch", "WebSearch"}

// encode is s as the value of --settings.
func (s callSettings) encode() string {
	// Strings, lists and maps of strings always encode.
	data, _ := json.Marshal(s)
	return string(data)
}

// arguments are the arguments of claude for one call of the model named m, with the instructions
// in the file at system, the settings laid over the account's, and the schema of the answer, when
// there is one. Each flag and its value are one argument, so that a value can never be read as a
// flag.
func arguments(m, system, settings string, schema json.RawMessage) []string {
	args := []string{
		"--print",
		"--output-format=json",
		"--model=" + m,
		"--system-prompt-file=" + system,
		"--safe-mode",
		"--setting-sources=user",
		"--settings=" + settings,
		"--strict-mcp-config",
		"--tools=",
		"--disable-slash-commands",
		"--no-session-persistence",
	}
	if schema != nil {
		var compact bytes.Buffer
		// Validate proved the schema to be JSON.
		_ = json.Compact(&compact, schema)
		args = append(args, "--json-schema="+compact.String())
	}
	return args
}

// keyVariable holds the key of the provider in the environment of claude, for keyHelper alone.
const keyVariable = "REMEMBER_MODEL_KEY"

// keyHelper is the apiKeyHelper of a call with a key: it prints the key from the environment of
// claude, so that the key is in no argument and in no file, and the account's settings cannot
// replace it, as they could ANTHROPIC_API_KEY.
const keyHelper = `printf %s "$` + keyVariable + `"`

// credentials are the variables through which claude finds a credential other than the key of the
// provider, or runs another provider, which a key set for the provider replaces: they are removed
// from the environment of claude, and emptied in the env of the call's settings, since the env of
// the account's settings would set them otherwise.
var credentials = []string{
	"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN",
	"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY",
}

// session are the variables through which a Claude Code session tells the processes it starts
// that they run inside it: a server started from a session, as in development, would otherwise
// run each call as a part of that session.
var session = []string{"CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_SSE_PORT"}

// CredentialVariables returns the variables through which claude finds a credential other than
// the key of a provider, or runs another provider.
func CredentialVariables() []string {
	return slices.Clone(credentials)
}

// SessionVariables returns the variables through which a Claude Code session tells the processes
// it starts that they run inside it.
func SessionVariables() []string {
	return slices.Clone(session)
}

// QuietVariables returns the variables, and their values, that keep claude to what it is asked: no
// update check, metric, report of errors or telemetry.
func QuietVariables() map[string]string {
	return maps.Clone(quiet)
}

// internal tells the hooks of Remember that the session is a call of the server, which they must
// not record.
const internal = "REMEMBER_INTERNAL"

// quiet are the variables that keep claude to the requests of the model: no update check, metric,
// report of errors or telemetry, whatever the environment of the server says.
var quiet = map[string]string{
	"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
	"CLAUDE_CODE_ENABLE_TELEMETRY":             "0",
}

// efforts are the effort levels of claude for the efforts of a request: New and Validate let no
// other effort through.
var efforts = map[model.Effort]string{
	model.EffortLow:    "low",
	model.EffortMedium: "medium",
	model.EffortHigh:   "high",
}

// effortVariable sets the effort of claude, over the effortLevel of any settings.
const effortVariable = "CLAUDE_CODE_EFFORT_LEVEL"

// retries is how many times claude tries again a request the API failed. Its own default, ten
// times over minutes, would turn a key the API refuses into a timeout: two quick tries cure a
// passing failure, and the jobs of the server retry the others.
const retries = "2"

// serverOnly are the variables of the server's environment, or of the env of its account's
// settings, that go with the server's own credentials: the base URL of its provider, and the
// headers claude sends along, which may prove the server to a gateway of its own. A call with the
// credentials of a person removes them from the environment of claude and empties them in the env
// of its settings, or sets the base URL the person gave: they must never reach an address a person
// gives.
var serverOnly = []string{"ANTHROPIC_BASE_URL", "ANTHROPIC_CUSTOM_HEADERS"}

// environment is the environment of claude for req, and the settings it lays over the account's:
// the environment of the server without session, plus the base URL of the provider when it has one
// and key, the key of the provider, unless empty, the effort, the bound of the answer and of the
// retries, internal and quiet. Each variable but the key is in the env of the settings too; the key
// reaches claude through keyHelper, in place of credentials. With own, the credentials of the person
// of req, their key and their base URL stand in for those of the provider, and serverOnly for the
// server's.
func (c *claudeCode) environment(req model.Request, own *credential.Kept, key string) ([]string, string) {
	set := map[string]string{internal: "1", "CLAUDE_CODE_MAX_RETRIES": retries}
	maps.Copy(set, quiet)
	if req.MaxOutputTokens > 0 {
		set["CLAUDE_CODE_MAX_OUTPUT_TOKENS"] = strconv.Itoa(req.MaxOutputTokens)
	}
	if c.baseURL != "" && own == nil {
		set["ANTHROPIC_BASE_URL"] = c.baseURL
	}
	effort := efforts[cmp.Or(req.Effort, c.spec.Effort)]
	if effort != "" {
		set[effortVariable] = effort
	}
	settings := callSettings{
		DisableAllHooks: true,
		Permissions:     callPermissions{Deny: denied},
		EffortLevel:     effort,
		Env:             maps.Clone(set),
	}
	if own != nil {
		withKey(set, &settings, own.Key)
		for _, name := range serverOnly {
			settings.Env[name] = ""
		}
		if own.BaseURL != "" {
			set["ANTHROPIC_BASE_URL"] = own.BaseURL
			settings.Env["ANTHROPIC_BASE_URL"] = own.BaseURL
		}
		drop := slices.Concat(session, credentials, serverOnly)
		return withVariables(c.environ(), set, drop), settings.encode()
	}
	drop := session
	if key != "" {
		withKey(set, &settings, key)
		drop = slices.Concat(session, credentials)
	}
	return withVariables(c.environ(), set, drop), settings.encode()
}

// withKey has claude send key alone: in keyVariable of set, which keyHelper of settings prints,
// with every variable of credentials emptied in the env of settings.
func withKey(set map[string]string, settings *callSettings, key string) {
	set[keyVariable] = key
	settings.APIKeyHelper = keyHelper
	for _, name := range credentials {
		settings.Env[name] = ""
	}
}

// withVariables returns env with the variables of set, in place of those of the same names, and
// without the variables of drop.
func withVariables(env []string, set map[string]string, drop []string) []string {
	out := make([]string, 0, len(env)+len(set))
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if _, replaced := set[name]; replaced || slices.Contains(drop, name) {
			continue
		}
		out = append(out, entry)
	}
	for _, name := range slices.Sorted(maps.Keys(set)) {
		out = append(out, name+"="+set[name])
	}
	return out
}

// locations are where the installers of Claude Code put claude, for a server whose PATH misses
// them, such as one launchd starts with the folders of the system alone. Those under the home
// folder come first, as they do in the PATH of a shell.
var locations = []string{
	".local/bin/claude",
	".claude/local/claude",
	"/opt/homebrew/bin/claude",
	"/usr/local/bin/claude",
}

// ErrNotInstalled is returned when claude is in none of the places its installers put it.
var ErrNotInstalled = errors.New("CLAUDE_NOT_INSTALLED")

// locate returns the claude of the PATH of the server, or else the one Installed finds under the
// home folder of the user.
func locate() (string, error) {
	if path, err := exec.LookPath("claude"); err == nil {
		return path, nil
	}
	home, err := kitconfig.Home()
	if err != nil {
		home = ""
	}
	return Installed(home)
}

// Installed returns the first claude of the places the installers of Claude Code put it, where the
// server runs it from when its PATH holds none: those under the home folder home first, which an
// empty home leaves out. It returns ErrNotInstalled when none holds one.
func Installed(home string) (string, error) {
	return firstExecutable(home, locations)
}

// firstExecutable returns the first of locations that is an executable file, those that are not
// absolute under home, which an empty home leaves out.
func firstExecutable(home string, locations []string) (string, error) {
	for _, location := range locations {
		if !filepath.IsAbs(location) {
			if home == "" {
				continue
			}
			location = filepath.Join(home, location)
		}
		if info, err := os.Stat(location); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return location, nil
		}
	}
	return "", fmt.Errorf("%w: claude is in neither the PATH of the server nor %s", ErrNotInstalled, strings.Join(locations, ", "))
}

// input is what claude reads for prompt. claude runs a prompt that starts with a slash as one of
// its commands instead of sending it, so such a prompt is sent after a line break.
func input(prompt string) string {
	if strings.HasPrefix(prompt, "/") {
		return "\n" + prompt
	}
	return prompt
}
