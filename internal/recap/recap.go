// Package recap builds the recap of a project (docs/memory.md): what a session that starts in it
// should know, in Markdown, from the database alone, with no model call, within its budget.
//
// It reads the active facts of the user, of the organization and of the project through
// knowledge.Facts, and the open threads of the project through session.Threads, both bound to one
// unit of work that only reads (store.Store.Read); the names of the machines that left the threads
// through Machines, which internal/person implements. It owns no table and provides no work in the
// background.
package recap

import (
	"context"

	"github.com/hubloo/remember/internal/project"
)

// The budget of a recap, in bytes of text (a KB is 1,024 bytes), the fixed block aside: each share
// counts the heading and the lines of its section.
const (
	// Budget is the whole budget the sections share.
	Budget = 8 * 1024
	// ShareUser is the share of "The user".
	ShareUser = 2 * 1024
	// ShareOrganization is the share of "Organization".
	ShareOrganization = 1536
	// ShareProject is the share of "This project".
	ShareProject = 3 * 1024
	// ShareThreads is the share of "Open threads".
	ShareThreads = 1536
	// ThreadsDays is how old an open thread may be, in days, and still be in the recap.
	ThreadsDays = 30
)

// Machines names the machines of a person: internal/person implements it.
type Machines interface {
	// Names returns the name of each machine of the person, by its id; a machine removed since is
	// left out.
	Names(ctx context.Context, person int64) (map[int64]string, error)
}

// Builder builds the recaps.
type Builder interface {
	// Build returns the recap of p for the person, in Markdown, in English: the fixed block "How to
	// use this memory", then "The user", "Organization", "This project" and "Open threads", each
	// line of memory ending with two spaces and its id. A section with no line is left out; a
	// memory with no line for p gives the empty string. For the zero p: "The user" and the open
	// threads written outside any project.
	Build(ctx context.Context, person int64, p project.Project) (string, error)
}
