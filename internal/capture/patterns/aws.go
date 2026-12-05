package patterns

import (
	"regexp"
	"strings"

	"github.com/hubloo/remember/internal/capture"
)

var (
	// awsKeyRun is a run of the characters of a secret key of AWS.
	awsKeyRun = regexp.MustCompile(`[A-Za-z0-9/+]{40,}`)
	// awsKeyID is the id of a long-term key or of temporary credentials.
	awsKeyID = regexp.MustCompile(`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b`)
)

// redactAWSLineSecrets redacts, on a line that holds the id of a key (AKIA, ASIA), a run of 40
// characters of base64 alone: the secret key of that id, wherever the text or the table output of
// the AWS command line puts it on the line. A commit hash, of hexadecimal digits, stays, and so
// does a line where these letters start no id (Asia/Tokyo).
func redactAWSLineSecrets(line string) string {
	if !awsKeyID.MatchString(line) {
		return line
	}
	return rule{re: awsKeyRun, secret: func(text string, m []int) (int, int, string, bool) {
		start, end := m[0], m[1]
		key := text[start:end]
		ok := len(key) == 40 && (end == len(text) || text[end] != '=') && !hexOnly(key)
		return start, end, "aws secret key", ok
	}}.redact(line)
}

// hexOnly reports whether s holds hexadecimal digits alone.
func hexOnly(s string) bool {
	return strings.Trim(s, "0123456789abcdefABCDEF") == ""
}

var (
	// secureStringObject finds an object of JSON whose type is a SecureString of SSM.
	secureStringObject = regexp.MustCompile(`\{[^{}]*\\?"Type\\?"[ \t]*:[ \t]*\\?"SecureString\\?"[^{}]*\}`)
	// secureStringValue finds the value of a parameter of SSM.
	secureStringValue = regexp.MustCompile(`\\?"Value\\?"[ \t]*:[ \t]*\\?"((?:[^"\\\n]|\\[^"\n])*)\\?"`)
)

// redactSecureStrings redacts the value of a parameter of SSM whose type is a SecureString, as
// get-parameter prints it decrypted.
func redactSecureStrings(text string) string {
	return replaceGroups(secureStringObject, text, func(m []int) string {
		return replaceGroups(secureStringValue, text[m[0]:m[1]], func(v []int) string {
			if v[3] == v[2] {
				return ""
			}
			return capture.Marker("secret")
		}, 1)
	}, 0)
}
