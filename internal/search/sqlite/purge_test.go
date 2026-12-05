package sqlite_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/database/migrations"
	database "github.com/hubloo/remember/internal/database/sqlite"
	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/search/sqlite"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// forget deletes the documents ids of the owner, and asks for a purge, in a unit of work, as the
// memory forgets.
func (f fixture) forget(t *testing.T, ids ...int64) {
	t.Helper()
	require.NoError(t, f.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		docs := f.Documents(tx)
		for _, id := range ids {
			require.NoError(t, docs.Delete(ctx, f.Owner, id))
		}
		return docs.Forgotten(ctx, f.Owner)
	}))
}

// file empties the WAL into the database, as the server does every half a minute, and returns the
// bytes of the file of the database.
func (f fixture) file(t *testing.T) []byte {
	t.Helper()
	var busy, log, copied int
	require.NoError(t, f.db.QueryRowContext(t.Context(), "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &log, &copied))
	require.Zero(t, busy)
	var path string
	require.NoError(t, f.db.QueryRowContext(t.Context(), "SELECT file FROM pragma_database_list WHERE name = 'main'").Scan(&path))
	file, err := os.ReadFile(filepath.Clean(path))
	require.NoError(t, err)
	return file
}

// separators returns the keys the full-text index gives its pages: the first letters of the word
// that begins each page, as many as tell it from the word that ends the page before.
func (f fixture) separators(t *testing.T) []string {
	t.Helper()
	// The first byte of a key tells the index it belongs to, the words or one of their prefixes.
	rows, err := f.db.QueryContext(t.Context(), "SELECT CAST(substr(term, 2) AS TEXT) FROM documents_fts_idx WHERE length(term) > 1")
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var keys []string
	for rows.Next() {
		var key string
		require.NoError(t, rows.Scan(&key))
		keys = append(keys, key)
	}
	require.NoError(t, rows.Err())
	return keys
}

// orphans returns the separators of the index no word of kept begins with: the first letters of a
// word forgotten.
func orphans(separators, kept []string) []string {
	var found []string
	for _, key := range separators {
		if key != "" && !slices.ContainsFunc(kept, func(word string) bool { return strings.HasPrefix(word, key) }) {
			found = append(found, key)
		}
	}
	return found
}

// word returns a word of r alone: z and twenty digits, which the tokenizer keeps whole and the
// index sorts apart from the words of the database.
func word(r *rand.Rand) string {
	digits := make([]byte, 20)
	for i := range digits {
		digits[i] = byte('0' + r.IntN(10))
	}
	return "z" + string(digits)
}

func TestAPurgeLeavesNoLetterOfAForgottenWordInTheFileOfTheDatabase(t *testing.T) {
	for _, c := range []struct {
		name   string
		merged bool
	}{
		{"on the segments the writes left", false},
		// optimize, which merges the segments, leaves one alone.
		{"on one segment, as a purge leaves the index", true},
	} {
		t.Run(c.name, func(t *testing.T) { purgeLeavesNoLetter(t, c.merged) })
	}
}

// purgeLeavesNoLetter forgets half the documents of an index, merged into one segment first if
// merged, purges it and finds no letter of a forgotten word left in the file of the database.
func purgeLeavesNoLetter(t *testing.T, merged bool) {
	t.Helper()
	f := newFixture(t)
	r := rand.New(rand.NewPCG(5, 6))
	// Half the documents are forgotten: enough words that some of theirs begin pages of the index.
	var kept, forgotten []string
	var ids []int64
	require.NoError(t, f.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		for i := range 300 {
			words := make([]string, 20)
			for j := range words {
				words[j] = word(r)
			}
			id, err := tx.IDs().Next(ctx, f.Owner, store.KindJournalEntry)
			require.NoError(t, err)
			text := strings.Join(words, " ")
			require.NoError(t, f.Documents(tx).Put(ctx, f.Owner, search.Document{
				ID: id, Kind: store.KindJournalEntry, Text: text, FirstLine: words[0], Live: true,
			}))
			if i%2 == 0 {
				kept = append(kept, words...)
				continue
			}
			forgotten = append(forgotten, words...)
			ids = append(ids, id)
		}
		return nil
	}))
	if merged {
		_, err := f.db.ExecContext(t.Context(), "INSERT INTO documents_fts (documents_fts) VALUES ('optimize')")
		require.NoError(t, err)
	}
	f.forget(t, ids...)
	// The deletion took every forgotten word out of the pages of the index, but the keys of the
	// pages keep the first letters of those that began one.
	left := orphans(f.separators(t), kept)
	require.NotEmpty(t, left)
	file := f.file(t)
	for _, key := range left {
		require.True(t, bytes.Contains(file, []byte(key)), key)
	}

	work := search.NewPurgeWork(f.Index)
	keys, err := work.Due(t.Context(), 10)
	require.NoError(t, err)
	require.Equal(t, []string{strconv.FormatInt(f.Owner, 10)}, keys)
	require.NoError(t, work.Run(t.Context(), keys[0]))

	assert.Empty(t, orphans(f.separators(t), kept))
	file = f.file(t)
	for _, key := range left {
		assert.False(t, bytes.Contains(file, []byte(key)), "the key %s of a page", key)
	}
	for _, w := range forgotten {
		// A page writes a word after the first of its own as the letters it adds to the word
		// before: the last twelve digits stand for it.
		assert.False(t, bytes.Contains(file, []byte(w[9:])), "the word %s", w)
	}
	for _, w := range kept[:20] {
		assert.Len(t, f.match(t, w), 1, "the word %s left", w)
	}
}

func TestAPurgeSparesThePeopleItPurgedAPurgeOfTheirOwnUntilTheyForgetAgain(t *testing.T) {
	f := newFixture(t)
	other := sqlitetest.AddPerson(t, f.db, "other")
	asks := func(person int64) {
		require.NoError(t, f.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			return f.Documents(tx).Forgotten(ctx, person)
		}))
	}
	asks(f.Owner)
	asks(other)
	require.NoError(t, f.Index.Purge(t.Context(), f.Owner))
	asks(f.Owner)
	// Without the full text, a rebuild fails: a purge that needs none goes through.
	_, err := f.db.ExecContext(t.Context(), "DROP TABLE documents_fts")
	require.NoError(t, err)

	require.NoError(t, f.Index.Purge(t.Context(), other), "the purge of the owner purged the other")
	err = f.Index.Purge(t.Context(), f.Owner)

	require.ErrorContains(t, err, "purge the full-text index", "the owner forgot again")
	people, purgingErr := f.Index.Purging(t.Context(), 10)
	require.NoError(t, purgingErr)
	assert.Equal(t, []int64{f.Owner}, people, "a purge that fails keeps its ask")
}

// clock returns a clock that moves by the next of steps each time it is read, and no more once
// they run out.
func clock(steps ...time.Duration) func() time.Time {
	var mu sync.Mutex
	now := time.Unix(1_800_000_000, 0)
	return func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		read := now
		if len(steps) > 0 {
			now, steps = now.Add(steps[0]), steps[1:]
		}
		return read
	}
}

// ask asks for a purge of the index of person, in a unit of work of its own.
func (f fixture) ask(t *testing.T, person int64) {
	t.Helper()
	require.NoError(t, f.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		return f.Documents(tx).Forgotten(ctx, person)
	}))
}

func TestAPurgeLogsHowLongItHeldTheWriteLockAndWaitedForIt(t *testing.T) {
	for _, c := range []struct {
		name         string
		waited, held time.Duration
		level        string
	}{
		{"a rebuild", 0, 200 * time.Millisecond, "debug"},
		{"a rebuild that holds the writes back", 0, 2 * time.Second, "warn"},
		{"a rebuild held back", 1500 * time.Millisecond, 10 * time.Millisecond, "warn"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			f.ask(t, f.Owner)
			var logs bytes.Buffer
			// Asked, begun once it waited, done once it held the lock.
			index := sqlite.NewIndexWithClock(f.db, zerolog.New(&logs), clock(c.waited, c.held))

			require.NoError(t, index.Purge(t.Context(), f.Owner))

			assert.JSONEq(t, fmt.Sprintf(`{"level":%q,"work":"search.purge","person":%d,"rebuilt":true,"held":%d,`+
				`"waited":%d,"message":"purge of the full-text index"}`, c.level, f.Owner, c.held.Milliseconds(),
				c.waited.Milliseconds()), strings.TrimSpace(logs.String()))
		})
	}
}

func TestAPurgeThatRebuildsNothingIsLoggedOnlyWhenSlow(t *testing.T) {
	f := newFixture(t)
	other := sqlitetest.AddPerson(t, f.db, "other")
	f.ask(t, f.Owner)
	f.ask(t, other)
	require.NoError(t, f.Index.Purge(t.Context(), f.Owner))
	var logs bytes.Buffer
	// A purge covered by the one before holds the lock 10 ms; one with no ask left, two seconds.
	index := sqlite.NewIndexWithClock(f.db, zerolog.New(&logs), clock(0, 10*time.Millisecond, 0, 0, 2*time.Second))

	require.NoError(t, index.Purge(t.Context(), other))
	require.Empty(t, logs.String())
	require.NoError(t, index.Purge(t.Context(), other))

	assert.JSONEq(t, fmt.Sprintf(`{"level":"warn","work":"search.purge","person":%d,"rebuilt":false,"held":2000,`+
		`"waited":0,"message":"purge of the full-text index"}`, other), strings.TrimSpace(logs.String()))
}

func TestAPurgeWhoseCommitFailsIsLoggedAsNoRebuild(t *testing.T) {
	f := newFixture(t)
	f.ask(t, f.Owner)
	// The drop of the ask writes a row that names no person, which SQLite checks at the commit
	// alone: the commit fails after the rebuild, and undoes it.
	_, err := f.db.ExecContext(t.Context(), "CREATE TABLE trap (person_id INTEGER REFERENCES people (id) "+
		"DEFERRABLE INITIALLY DEFERRED); CREATE TRIGGER trap AFTER DELETE ON index_purges "+
		"BEGIN INSERT INTO trap (person_id) VALUES (-1); END")
	require.NoError(t, err)
	var logs bytes.Buffer
	// Held two seconds, so that the purge is logged though it rebuilt nothing.
	index := sqlite.NewIndexWithClock(f.db, zerolog.New(&logs), clock(0, 2*time.Second))

	err = index.Purge(t.Context(), f.Owner)

	require.ErrorContains(t, err, "purge the full-text index")
	var line map[string]any
	require.NoError(t, json.Unmarshal(logs.Bytes(), &line), logs.String())
	assert.Equal(t, "warn", line["level"])
	assert.Equal(t, false, line["rebuilt"], "the rebuild was undone")
	assert.Contains(t, line["error"], "FOREIGN KEY constraint failed")
	people, err := f.Index.Purging(t.Context(), 10)
	require.NoError(t, err)
	assert.Equal(t, []int64{f.Owner}, people, "the ask stays")
}

func TestAnAskForAPurgeWakesThePurgeOnceKept(t *testing.T) {
	f := newFixture(t)
	ask := func(fail bool) error {
		return f.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			require.NoError(t, f.Documents(tx).Forgotten(ctx, f.Owner))
			assert.Zero(t, f.wakes.of(search.PurgeWorkName), "nothing wakes before the unit of work is kept")
			if fail {
				return errFailure
			}
			return nil
		})
	}

	require.ErrorIs(t, ask(true), errFailure)
	assert.Zero(t, f.wakes.of(search.PurgeWorkName), "a unit of work undone wakes nothing")
	require.NoError(t, ask(false))
	assert.Equal(t, 1, f.wakes.of(search.PurgeWorkName))
}

func TestThePurgesFailOnAClosedDatabase(t *testing.T) {
	f := newFixture(t)
	require.NoError(t, f.db.Close())

	_, purgingErr := f.Index.Purging(t.Context(), 1)
	purgeErr := f.Index.Purge(t.Context(), f.Owner)

	require.ErrorContains(t, purgingErr, "find the people waiting for a purge")
	require.ErrorContains(t, purgeErr, "purge the full-text index")
}

func TestThePurgesFailWithoutTheirTable(t *testing.T) {
	f := newFixture(t)
	_, err := f.db.ExecContext(t.Context(), "DROP TABLE index_purges")
	require.NoError(t, err)

	askErr := f.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		return f.Documents(tx).Forgotten(ctx, f.Owner)
	})
	purgeErr := f.Index.Purge(t.Context(), f.Owner)

	require.ErrorContains(t, askErr, "ask for a purge of the full-text index")
	require.ErrorContains(t, purgeErr, "purge the full-text index")
}

// BenchmarkPurge purges an index of 20,000 documents of a few hundred words each, drawn from a
// vocabulary of 30,000 as a language draws them, the most common the most often: how long the purge
// holds the write lock, which the writes of every person wait for.
func BenchmarkPurge(b *testing.B) {
	const n, batch = 20_000, 1000
	db, err := database.Open(b.Context(), filepath.Join(b.TempDir(), "remember.db"))
	require.NoError(b, err)
	b.Cleanup(func() { _ = db.Close() })
	_, err = database.Migrate(b.Context(), db, migrations.SQLite)
	require.NoError(b, err)
	s, index := storesqlite.New(db, zerolog.Nop()), sqlite.NewIndex(db, zerolog.Nop())
	documents := sqlite.BindDocuments(&wakes{counts: map[string]int{}})
	var person int64
	require.NoError(b, db.QueryRowContext(b.Context(), "INSERT INTO people (name, created_at) VALUES ('owner', 0) RETURNING id").Scan(&person))
	r := rand.New(rand.NewPCG(1, 2))
	zipf := rand.NewZipf(r, 1.1, 1, 29_999)
	vocabulary := make([]string, 30_000)
	for i := range vocabulary {
		letters := make([]byte, 4+r.IntN(6))
		for j := range letters {
			letters[j] = byte('a' + r.IntN(26))
		}
		vocabulary[i] = string(letters)
	}
	for start := 0; start < n; start += batch {
		require.NoError(b, s.WithTx(b.Context(), func(ctx context.Context, tx store.Tx) error {
			for range batch {
				words := make([]string, 150+r.IntN(300))
				for j := range words {
					words[j] = vocabulary[zipf.Uint64()]
				}
				id, err := tx.IDs().Next(ctx, person, store.KindJournalEntry)
				require.NoError(b, err)
				require.NoError(b, documents(tx).Put(ctx, person, search.Document{
					ID: id, Kind: store.KindJournalEntry, Text: strings.Join(words, " "), Live: true,
				}))
			}
			return nil
		}))
	}

	for b.Loop() {
		require.NoError(b, s.WithTx(b.Context(), func(ctx context.Context, tx store.Tx) error {
			return documents(tx).Forgotten(ctx, person)
		}))
		require.NoError(b, index.Purge(b.Context(), person))
	}
}
