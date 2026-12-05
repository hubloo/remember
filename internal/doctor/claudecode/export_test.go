package claudecode

import "github.com/hubloo/remember/internal/doctor"

// NewProviderWith returns Claude Code as a provider that finds claude where its installers put it
// with installed, for the tests to name places of their own.
func NewProviderWith(installed func(home string) (string, error)) doctor.Provider {
	return claudeCode{installed: installed}
}
