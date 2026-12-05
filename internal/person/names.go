package person

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxNameLength bounds the name of a person, in bytes.
	MaxNameLength = 64
	// MaxMachineNameLength bounds the name of a machine, in bytes: a host name has 253 at most.
	MaxMachineNameLength = 255
)

// CheckName refuses with ErrInvalidArgument a name no person may have. A person is named with 1 to
// MaxNameLength bytes of letters, digits, '-', '_' and '.', the first neither '-' nor '.', so that
// a command that takes a name never reads it as a flag or a path; the accounts of a system are
// named so. A letter that is not shown as itself (hidden), such as a Hangul filler, is refused.
func CheckName(name string) error {
	valid := name != "" && len(name) <= MaxNameLength && utf8.ValidString(name) &&
		name[0] != '-' && name[0] != '.' && strings.IndexFunc(name, notInName) < 0
	if !valid {
		return fmt.Errorf("%w: a person is named with 1 to %d bytes of visible letters, digits, '-', '_' "+
			"and '.', the first neither '-' nor '.'", ErrInvalidArgument, MaxNameLength)
	}
	return nil
}

// notInName tells whether the name of a person may not hold r.
func notInName(r rune) bool {
	return hidden(r) || !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' && r != '.'
}

// CheckMachineName refuses with ErrInvalidArgument a name no machine may have: a machine is named
// with 1 to MaxMachineNameLength bytes of UTF-8, not white space alone, and without a character
// that is not shown as itself (hidden), so that the administration and the recap list it on one
// line, as it reads.
func CheckMachineName(name string) error {
	valid := strings.TrimSpace(name) != "" && len(name) <= MaxMachineNameLength && utf8.ValidString(name) &&
		strings.IndexFunc(name, hidden) < 0
	if !valid {
		return fmt.Errorf("%w: a machine is named with 1 to %d bytes of UTF-8, not white space alone, "+
			"without a control, format, separator, private or invisible character", ErrInvalidArgument,
			MaxMachineNameLength)
	}
	return nil
}

// hidden tells whether r is not shown as itself, and could make a name read as another or show
// nothing: a control or format character (a reversal of the direction of the text, a space of no
// width), a separator of lines or paragraphs, a character of private use, a surrogate, a character
// a text shows as nothing (a Hangul filler, the combining grapheme joiner), or a variation
// selector.
func hidden(r rune) bool {
	return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp, unicode.Co, unicode.Cs,
		unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
}
