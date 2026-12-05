package sqlite_test

import (
	"testing"

	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	jobssqlite "github.com/hubloo/remember/internal/jobs/sqlite"
	"github.com/hubloo/remember/internal/knowledge/knowledgetest"
	"github.com/hubloo/remember/internal/knowledge/sqlite"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// subject returns the repositories of the package on a database of their own.
func subject(t *testing.T) knowledgetest.Subject {
	t.Helper()
	db := sqlitetest.Open(t)
	return knowledgetest.Subject{
		Store:    storesqlite.New(db, zerolog.Nop()),
		Facts:    sqlite.Facts,
		Drafts:   sqlite.Drafts,
		Rewrites: sqlite.Rewrites,
		Ledger:   jobssqlite.NewLedger(db),
		Owner:    sqlitetest.AddPerson(t, db, "owner"),
		Other:    sqlitetest.AddPerson(t, db, "other"),
	}
}

func TestTheFactsPassTheirContract(t *testing.T) {
	knowledgetest.RunFacts(t, subject)
}

func TestTheDraftsPassTheirContract(t *testing.T) {
	knowledgetest.RunDrafts(t, subject)
}

func TestTheRewritesPassTheirContract(t *testing.T) {
	knowledgetest.RunRewrites(t, subject)
}
