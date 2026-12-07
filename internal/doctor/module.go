package doctor

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"slices"
	"time"

	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/autostart"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/keystore"
)

// The groups of Fx the implementations give the doctor their agents and their providers in.
const (
	agentsGroup    = `group:"doctor.agents"`
	providersGroup = `group:"doctor.providers"`
	embeddersGroup = `group:"doctor.embedders"`
)

// AsAgent annotates the constructor of an Agent, for the doctor to check it on the machine.
func AsAgent(constructor any) any {
	return fx.Annotate(constructor, fx.As(new(Agent)), fx.ResultTags(agentsGroup))
}

// AsProvider annotates the constructor of a Provider, for the doctor to check it on the server's
// machine.
func AsProvider(constructor any) any {
	return fx.Annotate(constructor, fx.As(new(Provider)), fx.ResultTags(providersGroup))
}

// AsEmbedder annotates the constructor of an Embedder, for the doctor to check it on the server's
// machine.
func AsEmbedder(constructor any) any {
	return fx.Annotate(constructor, fx.As(new(Embedder)), fx.ResultTags(embeddersGroup))
}

// Module provides the Checks from the home folder, the Autostart, the KeyStore of the machine, the
// Ledger of the database of the server, and the agents, the providers and the embedders the
// implementations give.
var Module = fx.Module("doctor", fx.Provide(NewChecks))

// Checks are the checks of `remember doctor`, in the order of the report.
type Checks []Check

// Sources are what the checks look at.
type Sources struct {
	fx.In

	Home      config.Home
	Autostart autostart.Autostart
	// Keys is the key of this machine, which it reaches the server of its pairing with.
	Keys      keystore.KeyStore
	Ledger    Ledger
	Agents    []Agent    `group:"doctor.agents"`
	Providers []Provider `group:"doctor.providers"`
	Embedders []Embedder `group:"doctor.embedders"`
	// Now is the time it is; time.Now when none is given.
	Now func() time.Time `optional:"true"`
}

// NewChecks returns the checks of the machine: its home folder, each agent and the setup of
// Remember in it, the log of the hooks, its pairing and the server it reaches; then, when the database of the server is on this machine,
// those of the server: that it runs, that it starts with the session, its configuration, the login
// of each provider its models use, its embedding model, its database and the work it set aside.
// At a home whose socket does not fit, where no server can listen, the check that it runs says so,
// and how it starts and what it runs are not checked: their advice would be an install that
// refuses the home.
func NewChecks(s Sources) Checks {
	now := s.Now
	if now == nil {
		now = time.Now
	}
	checks := Checks{NewHomeCheck(s.Home, nil)}
	for _, agent := range slices.SortedFunc(slices.Values(s.Agents), func(a, b Agent) int {
		return cmp.Compare(a.Name(), b.Name())
	}) {
		checks = append(checks, NewAgentCheck(agent), NewSetupCheck(agent))
	}
	checks = append(checks,
		NewHooksCheck(s.Home.HooksLog(), now),
		NewPairingCheck(s.Home),
		NewServerCheck(s.Home, s.Keys),
	)
	if _, err := os.Stat(s.Home.Database()); errors.Is(err, fs.ErrNotExist) {
		return checks
	}
	checks = append(checks, NewRunningCheck(s.Home))
	if s.Home.CheckSocket() == nil {
		checks = append(checks, serverChecks(s)...)
	}
	return append(checks, NewDatabaseCheck(s.Home), NewSetAsideCheck(s.Home, s.Ledger))
}

// serverChecks returns the checks of how the server of the machine starts and what it runs: that
// it starts with the session, its configuration, the login of each provider its models use and its
// embedding model.
func serverChecks(s Sources) Checks {
	server, err := config.LoadServer()
	used := usedProviders(server, s.Providers)
	providers := make([]Provider, 0, len(used))
	for _, u := range used {
		providers = append(providers, u.provider)
	}
	checks := Checks{
		NewAutostartCheck(s.Home, s.Autostart, providers),
		NewConfigCheck(s.Home, s.Autostart, server, err),
	}
	for _, u := range used {
		checks = append(checks, NewLoginCheck(s.Home, s.Autostart, u.provider, u.names))
	}
	if embedder := embedderOf(server, s.Embedders); err == nil && embedder != nil {
		checks = append(checks, NewEmbeddingCheck(s.Home, embedder, server.Embedding.Model))
	}
	return checks
}

// embedderOf returns the Embedder of the type of the provider of the embedding of server; nil when
// no Embedder checks that type.
func embedderOf(server config.Server, all []Embedder) Embedder {
	typ := server.Providers[server.Embedding.Provider].Type
	i := slices.IndexFunc(all, func(e Embedder) bool { return e.Type() == typ })
	if typ == "" || i < 0 {
		return nil
	}
	return all[i]
}

// used is a Provider the models of the server run with, and the names of the providers of the
// configuration of its type they name.
type used struct {
	provider Provider
	names    []string
}

// usedProviders returns the providers of all the roles of server run with, in the order of the
// roles, each once: those of a type no Provider checks are left out.
func usedProviders(server config.Server, all []Provider) []used {
	var out []used
	for _, role := range []config.Role{server.Models.Fast, server.Models.Strong} {
		typ := server.Providers[role.Provider].Type
		i := slices.IndexFunc(all, func(p Provider) bool { return p.Type() == typ })
		if typ == "" || i < 0 {
			continue
		}
		j := slices.IndexFunc(out, func(u used) bool { return u.provider.Type() == typ })
		if j < 0 {
			out = append(out, used{provider: all[i]})
			j = len(out) - 1
		}
		if !slices.Contains(out[j].names, role.Provider) {
			out[j].names = append(out[j].names, role.Provider)
		}
	}
	return out
}
