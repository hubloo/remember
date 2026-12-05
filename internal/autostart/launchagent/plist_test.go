package launchagent_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/autostart"
	"github.com/hubloo/remember/internal/autostart/launchagent"
)

// plutil is the reader of property lists of macOS, which reads them as launchd does.
const plutil = "/usr/bin/plutil"

// readWithPlutil returns the property list data as plutil reads it, after plutil checked it; it
// skips, saying so, where there is no plutil.
func readWithPlutil(t *testing.T, data []byte) map[string]any {
	t.Helper()
	if _, err := os.Stat(plutil); err != nil {
		t.Skip("plutil reads property lists as launchd does, and macOS alone has it")
	}
	path := filepath.Join(t.TempDir(), "job.plist")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	lint, err := exec.CommandContext(t.Context(), plutil, "-lint", path).CombinedOutput()
	require.NoError(t, err, string(lint))
	out, err := exec.CommandContext(t.Context(), plutil, "-convert", "json", "-o", "-", path).Output()
	require.NoError(t, err)
	var plist map[string]any
	require.NoError(t, json.Unmarshal(out, &plist))
	return plist
}

var sample = autostart.Server{
	Program: "/Users/you/go/bin/remember", Home: "/Users/you/.remember",
	Network: "mtls", Address: ":7444", PublicURL: "https://memory.example.com/?a=1&b=<2>",
	Path: "/opt/homebrew/bin:/usr/bin:/bin",
}

func TestEncodeWritesTheJobOfTheServer(t *testing.T) {
	t.Parallel()

	plist := readWithPlutil(t, launchagent.Encode(sample, false))

	assert.Equal(t, map[string]any{
		"Label":            "io.github.hubloo.remember",
		"ProgramArguments": []any{"/Users/you/go/bin/remember", "serve"},
		"EnvironmentVariables": map[string]any{
			"REMEMBER_HOME":       "/Users/you/.remember",
			"REMEMBER_NETWORK":    "mtls",
			"REMEMBER_ADDRESS":    ":7444",
			"REMEMBER_PUBLIC_URL": "https://memory.example.com/?a=1&b=<2>",
			"PATH":                "/opt/homebrew/bin:/usr/bin:/bin",
		},
		"StandardOutPath":   "/Users/you/.remember/server/remember.log",
		"StandardErrorPath": "/Users/you/.remember/server/remember.log",
		"RunAtLoad":         true,
		"KeepAlive":         map[string]any{"SuccessfulExit": false},
		"ThrottleInterval":  float64(30),
		"ProcessType":       "Interactive",
	}, plist)
}

func TestEncodeWritesAJobOfTheBackgroundDomain(t *testing.T) {
	t.Parallel()

	plist := readWithPlutil(t, launchagent.Encode(sample, true))

	assert.Equal(t, "Background", plist["LimitLoadToSessionType"], "launchd loads it again at a login without a screen")
	assert.Equal(t, []any{"/Users/you/go/bin/remember", "serve"}, plist["ProgramArguments"])
}

func TestEncodeEscapesWhatThePathsHold(t *testing.T) {
	t.Parallel()
	odd := sample
	odd.Program = `/Users/you/bin/<remember>&"co" l'été`

	plist := readWithPlutil(t, launchagent.Encode(odd, false))

	assert.Equal(t, []any{`/Users/you/bin/<remember>&"co" l'été`, "serve"}, plist["ProgramArguments"])
}

func TestDecodeReadsBackWhatEncodeWrote(t *testing.T) {
	t.Parallel()
	alone := autostart.Server{Program: `/Users/you/bin/<remember>&"co" l'été`, Home: "/Users/you/.remember"}

	for _, want := range []autostart.Server{sample, alone} {
		for _, background := range []bool{false, true} {
			got, err := launchagent.Decode(launchagent.Encode(want, background))

			require.NoError(t, err)
			assert.Equal(t, want, got)
		}
	}
}

func TestDecodeReadsAJobEditedByHand(t *testing.T) {
	t.Parallel()
	data := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>io.github.hubloo.remember</string>
	<key>Program</key>
	<string>/opt/remember/remember</string>
	<key>ProgramArguments</key>
	<array><string>remember</string><string>serve</string></array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>REMEMBER_HOME</key><string>/srv/remember</string>
		<key>REMEMBER_LOG_LEVEL</key><string>debug</string>
	</dict>
	<key>KeepAlive</key>
	<true/>
	<key>ThrottleInterval</key>
	<integer>30</integer>
</dict>
</plist>
`)

	got, err := launchagent.Decode(data)

	require.NoError(t, err)
	assert.Equal(t, autostart.Server{Program: "/opt/remember/remember", Home: "/srv/remember"}, got)
}

func TestDecodeRefusesWhatIsNotTheJobOfAProgram(t *testing.T) {
	t.Parallel()
	for name, data := range map[string]string{
		"not XML":                 "{}",
		"no dictionary":           `<plist version="1.0"><array/></plist>`,
		"cut short":               `<plist version="1.0"><dict><key>Label</key>`,
		"broken in an array":      `<plist version="1.0"><dict><key>ProgramArguments</key><array><string>a</array></dict></plist>`,
		"broken in a boolean":     `<plist version="1.0"><dict><key>RunAtLoad</key><true></dict></plist>`,
		"broken in a string":      `<plist version="1.0"><dict><key>Label</key><string><b></string></dict></plist>`,
		"a value without a key":   `<plist version="1.0"><dict><string>a</string></dict></plist>`,
		"no program":              `<plist version="1.0"><dict><key>Label</key><string>a</string></dict></plist>`,
		"a program not a string":  `<plist version="1.0"><dict><key>ProgramArguments</key><array><true/></array></dict></plist>`,
		"a variable not a string": `<plist version="1.0"><dict><key>Program</key><string>/a</string><key>EnvironmentVariables</key><dict><key>A</key><true/></dict></dict></plist>`,
	} {
		_, err := launchagent.Decode([]byte(data))

		require.ErrorIs(t, err, autostart.ErrMalformed, name)
	}
}
