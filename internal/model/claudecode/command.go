package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/pkg/kit/config"
)

// settings are the settings a call lays over those of the account: no hook runs, whichever the
// account declared, and nothing is read, run or fetched for the prompt. Claude Code reads the file
// a prompt names after an @, or lists its folder, into the request even without a tool: denying
// Read stops it, and a deny wins over whatever the account allows.
const settings = `{"disableAllHooks":true,"permissions":{"deny":["Read","Edit","Write","Bash","WebFetch","WebSearch"]}}`

// arguments are the arguments of claude for one call of the model named m, with the instructions
// in the file at system and the schema of the answer, when there is one. Each flag and its value
// are one argument, so that a value can never be read as a flag.
func arguments(m, system string, schema json.RawMessage) []string {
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

// credentials are the variables through which claude finds credentials other than an API key,
// which a key set for the provider replaces.
var credentials = []string{"ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN"}

// internal tells the hooks of Remember that the session is a call of the server, which they must
// not record.
const internal = "REMEMBER_INTERNAL"

// quiet are the variables that keep claude to the requests of the model: no update check, metric,
// report of errors or telemetry, whatever the environment of the server says.
var quiet = map[string]string{
	"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
	"CLAUDE_CODE_ENABLE_TELEMETRY":             "0",
}

// retries is how many times claude tries again a request the API failed. Its own default, ten
// times over minutes, would turn a key the API refuses into a timeout: two quick tries cure a
// passing failure, and the jobs of the server retry the others.
const retries = "2"

// environment is the environment of claude for req: the environment of the server, the base URL
// and the key of the provider when it has them, the bound of the answer and of the retries,
// internal and quiet.
func (c *claudeCode) environment(ctx context.Context, req model.Request) ([]string, error) {
	set := map[string]string{internal: "1", "CLAUDE_CODE_MAX_RETRIES": retries}
	maps.Copy(set, quiet)
	var drop []string
	if req.MaxOutputTokens > 0 {
		set["CLAUDE_CODE_MAX_OUTPUT_TOKENS"] = strconv.Itoa(req.MaxOutputTokens)
	}
	if c.baseURL != "" {
		set["ANTHROPIC_BASE_URL"] = c.baseURL
	}
	key, ok, err := c.keys.Key(ctx, c.spec.Provider)
	if err != nil {
		return nil, fmt.Errorf("%w: read the key of the provider %q: %w", model.ErrUnavailable, c.spec.Provider, err)
	}
	if ok && key != "" {
		set["ANTHROPIC_API_KEY"] = key
		drop = credentials
	}
	return withVariables(c.environ(), set, drop), nil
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

// locate returns the claude of the PATH of the server, or else the first of locations.
func locate() (string, error) {
	if path, err := exec.LookPath("claude"); err == nil {
		return path, nil
	}
	home, err := config.Home()
	if err != nil {
		home = ""
	}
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
	return "", fmt.Errorf("find claude: in neither the PATH of the server nor %s", strings.Join(locations, ", "))
}

// input is what claude reads for prompt. claude runs a prompt that starts with a slash as one of
// its commands instead of sending it, so such a prompt is sent after a line break.
func input(prompt string) string {
	if strings.HasPrefix(prompt, "/") {
		return "\n" + prompt
	}
	return prompt
}
