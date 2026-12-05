package claudecode

import "strings"

// safe are the characters a word of a command needs no quotes for.
const safe = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_@%+=:,./-"

// quote writes a word for the shell, in single quotes when it holds anything but safe characters.
func quote(word string) string {
	if word != "" && strings.Trim(word, safe) == "" {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

// splitWords splits a command line into its words as the shell would, with its quotes and
// escapes; false for a quote left open. Anything else of the shell, a variable or an operator,
// stays in the words as written, so that a command doing more than running one program never
// reads as one.
func splitWords(line string) ([]string, bool) {
	var words []string
	var word strings.Builder
	inWord := false
	var quoting rune
	escaped := false
	for _, r := range line {
		switch {
		case escaped:
			word.WriteRune(r)
			escaped = false
		case quoting == '\'':
			if r == '\'' {
				quoting = 0
			} else {
				word.WriteRune(r)
			}
		case quoting == '"':
			switch r {
			case '"':
				quoting = 0
			case '\\':
				escaped = true
			default:
				word.WriteRune(r)
			}
		case r == '\\':
			escaped, inWord = true, true
		case r == '\'' || r == '"':
			quoting, inWord = r, true
		case r == ' ' || r == '\t' || r == '\n':
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
		default:
			word.WriteRune(r)
			inWord = true
		}
	}
	if quoting != 0 || escaped {
		return nil, false
	}
	if inWord {
		words = append(words, word.String())
	}
	return words, true
}
