// Package mcptest is the contract every Memory passes, and the fake the tests of others read and
// write the memory through.
package mcptest

import (
	"context"
	"strconv"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/mcp"
	"github.com/hubloo/remember/internal/project"
)

var (
	// here is the project of the sessions of the contract.
	here = project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}
	// elsewhere is a project of another organization.
	elsewhere = project.Project{Key: "github.com/hubloo/remember", Organization: "github.com/hubloo", Name: "remember"}
)

// unheard is an identifier no memory of the contract holds.
const unheard mcp.ID = 1 << 62

// Run runs the contract against the Memory open returns, each one new and empty.
func Run(t *testing.T, open func(t *testing.T) mcp.Memory) {
	t.Helper()

	t.Run("remembers a new fact and reads it in full", func(t *testing.T) {
		memory := open(t)

		done, err := memory.Remember(t.Context(), fact("In this project, the tests run with go test.", here))

		require.NoError(t, err)
		assert.NotZero(t, done.ID)
		assert.False(t, done.Known)
		assert.Zero(t, done.Replaced)
		entries, err := memory.Get(t.Context(), []mcp.ID{done.ID})
		require.NoError(t, err)
		require.Len(t, entries, 1)
		assert.Equal(t, done.ID, entries[0].ID)
		assert.Equal(t, "fact", entries[0].Kind)
		assert.Contains(t, entries[0].Text, "the tests run with go test")
		assert.False(t, entries[0].Date.IsZero())
		assert.Zero(t, entries[0].ReplacedBy)
	})

	t.Run("knows a fact remembered twice", func(t *testing.T) {
		memory := open(t)
		first, err := memory.Remember(t.Context(), fact("In this project, the tests run with go test.", here))
		require.NoError(t, err)

		again, err := memory.Remember(t.Context(), fact("In this project, the tests run with go test.", here))

		require.NoError(t, err)
		assert.True(t, again.Known)
		assert.Equal(t, first.ID, again.ID)
	})

	t.Run("replaces a fact, which stays readable", func(t *testing.T) {
		memory := open(t)
		old, err := memory.Remember(t.Context(), fact("In this project, the tests run with make test.", here))
		require.NoError(t, err)
		correction := fact("In this project, the tests run with go test.", here)
		correction.Replaces = old.ID

		done, err := memory.Remember(t.Context(), correction)

		require.NoError(t, err)
		assert.NotEqual(t, old.ID, done.ID)
		assert.False(t, done.Known)
		assert.Equal(t, old.ID, done.Replaced)
		entries, err := memory.Get(t.Context(), []mcp.ID{old.ID})
		require.NoError(t, err)
		require.Len(t, entries, 1)
		assert.Equal(t, done.ID, entries[0].ReplacedBy)
	})

	t.Run("writes nothing to replace an identifier that names nothing", func(t *testing.T) {
		memory := open(t)
		correction := fact("In this project, the tests run with go test.", here)
		correction.Replaces = unheard

		_, err := memory.Remember(t.Context(), correction)

		require.ErrorIs(t, err, mcp.ErrNotFound)
		done, err := memory.Remember(t.Context(), fact("In this project, the tests run with go test.", here))
		require.NoError(t, err)
		assert.False(t, done.Known, "the refused fact was not written")
	})

	t.Run("forgets for real", func(t *testing.T) {
		memory := open(t)
		done, err := memory.Remember(t.Context(), fact("In this project, the zanzibar flag is off.", here))
		require.NoError(t, err)

		require.NoError(t, memory.Forget(t.Context(), done.ID))

		entries, err := memory.Get(t.Context(), []mcp.ID{done.ID})
		require.NoError(t, err)
		assert.Empty(t, entries)
		hits, err := memory.Search(t.Context(), mcp.Query{Text: "zanzibar", Project: here, In: mcp.AllProjects, Limit: 10})
		require.NoError(t, err)
		assert.NotContains(t, ids(hits), done.ID)
		require.ErrorIs(t, memory.Forget(t.Context(), done.ID), mcp.ErrNotFound, "forgotten already")
	})

	t.Run("forgets nothing for an identifier that names nothing", func(t *testing.T) {
		require.ErrorIs(t, open(t).Forget(t.Context(), unheard), mcp.ErrNotFound)
	})

	t.Run("gets the identifiers it holds and leaves out the others", func(t *testing.T) {
		memory := open(t)
		first, err := memory.Remember(t.Context(), fact("In this project, the tests run with go test.", here))
		require.NoError(t, err)
		second, err := memory.Remember(t.Context(), fact("In this project, the code is formatted with gofmt.", here))
		require.NoError(t, err)

		entries, err := memory.Get(t.Context(), []mcp.ID{unheard, second.ID, first.ID})

		require.NoError(t, err)
		got := make([]mcp.ID, 0, len(entries))
		for _, e := range entries {
			got = append(got, e.ID)
		}
		assert.ElementsMatch(t, []mcp.ID{first.ID, second.ID}, got)
	})

	t.Run("searches the project of the session and no other", func(t *testing.T) {
		memory := open(t)
		mine := remember(t, memory, here, 2)
		theirs := remember(t, memory, elsewhere, 1)

		hits, err := memory.Search(t.Context(), mcp.Query{Text: "zanzibar", Project: here, Limit: 10})

		require.NoError(t, err)
		assert.Subset(t, ids(hits), mine)
		assert.NotContains(t, ids(hits), theirs[0])
		for _, hit := range hits {
			assert.NotEmpty(t, hit.Line, "#%d", hit.ID)
		}
	})

	t.Run("searches a project named, or every project", func(t *testing.T) {
		memory := open(t)
		mine := remember(t, memory, here, 1)
		theirs := remember(t, memory, elsewhere, 1)

		named, err := memory.Search(t.Context(), mcp.Query{Text: "zanzibar", Project: here, In: elsewhere.Name, Limit: 10})
		require.NoError(t, err)
		every, err := memory.Search(t.Context(), mcp.Query{Text: "zanzibar", Project: here, In: mcp.AllProjects, Limit: 10})
		require.NoError(t, err)

		assert.Contains(t, ids(named), theirs[0])
		assert.Subset(t, ids(every), append(mine, theirs...))
	})

	t.Run("answers at most the limit", func(t *testing.T) {
		memory := open(t)
		remember(t, memory, here, 3)

		hits, err := memory.Search(t.Context(), mcp.Query{Text: "zanzibar", Project: here, Limit: 2})

		require.NoError(t, err)
		assert.NotEmpty(t, hits)
		assert.LessOrEqual(t, len(hits), 2)
	})

	t.Run("searches a project of the session it does not know yet", func(t *testing.T) {
		hits, err := open(t).Search(t.Context(), mcp.Query{Text: "zanzibar", Project: here, Limit: 10})

		require.NoError(t, err)
		assert.Empty(t, hits)
	})

	t.Run("refuses a project named that it does not know", func(t *testing.T) {
		memory := open(t)
		remember(t, memory, here, 1)

		_, err := memory.Search(t.Context(), mcp.Query{Text: "zanzibar", Project: here, In: "no-such-project", Limit: 10})

		require.ErrorIs(t, err, mcp.ErrUnknownProject)
	})

	t.Run("refuses a project named while it knows no project", func(t *testing.T) {
		memory := open(t)

		_, err := memory.Search(t.Context(), mcp.Query{Text: "zanzibar", Project: here, In: "no-such-project", Limit: 10})
		require.ErrorIs(t, err, mcp.ErrUnknownProject)
		known, err := memory.Projects(t.Context())

		require.NoError(t, err)
		assert.Empty(t, known)
	})

	t.Run("lists the projects a search can name", func(t *testing.T) {
		memory := open(t)
		remember(t, memory, here, 1)
		remember(t, memory, elsewhere, 1)

		known, err := memory.Projects(t.Context())

		require.NoError(t, err)
		assert.Subset(t, known, []string{here.Name, elsewhere.Name})
		for _, name := range known {
			_, err := memory.Search(t.Context(), mcp.Query{Text: "zanzibar", Project: here, In: name, Limit: 10})
			require.NoError(t, err, name)
		}
	})

	t.Run("is safe for concurrent use", func(t *testing.T) {
		memory := open(t)
		const callers = 8
		var wg sync.WaitGroup
		errs := make(chan error, 2*callers)
		written := make(chan mcp.ID, callers)
		for i := range callers {
			wg.Go(func() {
				done, err := memory.Remember(t.Context(), fact("In this project, the zanzibar rule "+strconv.Itoa(i)+" holds.", here))
				errs <- err
				written <- done.ID
			})
			wg.Go(func() {
				_, err := memory.Search(t.Context(), mcp.Query{Text: "zanzibar", Project: here, Limit: 10})
				errs <- err
			})
		}
		wg.Wait()
		close(errs)
		close(written)

		for err := range errs {
			require.NoError(t, err)
		}
		distinct := map[mcp.ID]bool{}
		for id := range written {
			distinct[id] = true
		}
		assert.Len(t, distinct, callers)
	})

	t.Run("ends a call whose context ended", func(t *testing.T) {
		memory := open(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		_, err := memory.Search(ctx, mcp.Query{Text: "zanzibar", Project: here, Limit: 10})

		require.Error(t, err)
	})
}

func fact(statement string, p project.Project) mcp.Fact {
	return mcp.Fact{Statement: statement, Why: "The maintainers decided so.", Project: p}
}

// remember writes n facts of project that a search for "zanzibar" finds, and returns their
// identifiers.
func remember(t *testing.T, memory mcp.Memory, p project.Project, n int) []mcp.ID {
	t.Helper()
	written := make([]mcp.ID, 0, n)
	for i := range n {
		statement := "In the project " + p.Name + ", zanzibar setting " + strconv.Itoa(i) + " is on."
		done, err := memory.Remember(t.Context(), fact(statement, p))
		require.NoError(t, err)
		written = append(written, done.ID)
	}
	return written
}

func ids(hits []mcp.Hit) []mcp.ID {
	out := make([]mcp.ID, 0, len(hits))
	for _, hit := range hits {
		out = append(out, hit.ID)
	}
	return out
}
