package person_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/person"
)

func TestCheckNameTakesTheNamesOfAccounts(t *testing.T) {
	for _, name := range []string{
		"ada", "Ada", "ada.lovelace", "ada_lovelace", "ada-lovelace", "_remember", "ada2", "café", "한글", "7",
		strings.Repeat("a", person.MaxNameLength),
	} {
		require.NoError(t, person.CheckName(name), name)
	}
}

func TestCheckNameRefusesWhatAFlagOrAPathCouldBe(t *testing.T) {
	for _, name := range []string{
		"", "-ada", ".ada", "..", "ada lovelace", "ada/lovelace", "ada\n", "ada@example", "\xff",
		"ada\u202e", "a\u200bda", "ada\u2028", "\ufeffada",
		"\u3164", "ada\u3164", "a\u115fda", "ada\u1160", "ada\uffa0", "a\u034fda", "ada\ufe00", "ada\ufe0f",
		"ada\U000e0100", "ada\U000e01ef",
		strings.Repeat("a", person.MaxNameLength+1),
	} {
		require.ErrorIs(t, person.CheckName(name), person.ErrInvalidArgument, name)
	}
}

func TestCheckMachineNameTakesTheNamesOfHosts(t *testing.T) {
	for _, name := range []string{
		"laptop", "Ada's MacBook Pro", "build-1.example.com", "ordinateur portable", "café\u00a01", "ノート", "한글",
		strings.Repeat("a", person.MaxMachineNameLength),
	} {
		require.NoError(t, person.CheckMachineName(name), name)
	}
}

func TestCheckMachineNameRefusesWhatIsNotShownAsItself(t *testing.T) {
	for _, name := range []string{
		"", " ", "\t", "lap\ntop", "lap\x00top", "lap\u0085top", "\xff",
		"laptop\u202epot", "lap\u200btop", "lap\u2028top", "lap\u2029top", "lap\u00adtop", "\ufefflaptop",
		"lap\ue000top", "lap\U000f0000top", "lap\u2066top",
		"\u3164", " \u3164 ", "lap\u3164top", "\u115f", "\u1160", "\uffa0", "lap\u034ftop", "lap\ufe00top",
		"lap\ufe0ftop", "lap\U000e0100top", "lap\U000e01eftop",
		strings.Repeat("a", person.MaxMachineNameLength+1),
	} {
		require.ErrorIs(t, person.CheckMachineName(name), person.ErrInvalidArgument, name)
	}
}
