package sqlite

import (
	"strings"

	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/store"
)

// where returns the condition on the documents d that f reads, and its arguments: the SQL of
// search.Filter.Matches, which the vectors in memory read in Go, so that both read the same
// documents.
func where(f search.Filter) (string, []any) {
	var conditions []string
	var args []any
	if !f.Before.IsZero() {
		conditions = append(conditions, "d.created_at < ?")
		args = append(args, f.Before.UnixNano())
	}
	if !f.Session.IsZero() {
		conditions = append(conditions, "NOT (d.session_agent = ? AND d.session_id = ? AND d.created_at >= ?)")
		args = append(args, f.Session.Agent, f.Session.ID, f.Since.UnixNano())
	}
	switch {
	case f.Place != nil:
		place, placeArgs := placed(*f.Place)
		conditions = append(conditions, "d.kind = ? AND d.state IN (?, ?)", place)
		args = append(args, string(store.KindFact), string(records.StateActive), string(records.StateContested))
		args = append(args, placeArgs...)
	case f.All:
		conditions = append(conditions, "d.live = 1")
	default:
		user, userArgs := placed(records.Place{Level: records.LevelUser})
		organization, organizationArgs := placed(records.Place{Level: records.LevelOrganization, Key: f.Organization})
		inProject, projectArgs := placed(records.Place{Level: records.LevelProject, Key: f.Project})
		conditions = append(conditions, "d.live = 1",
			"(d.kind != ? AND d.project = ? OR d.kind = ? AND ("+user+" OR "+organization+" OR "+inProject+"))")
		args = append(args, string(store.KindFact), f.Project, string(store.KindFact))
		args = append(append(append(args, userArgs...), organizationArgs...), projectArgs...)
	}
	return strings.Join(conditions, " AND "), args
}

// placed returns the condition on the facts d whose place is p, as records.PlaceIn places them: a
// fact written outside any project is of the user level, and one of the organization level written
// in a project without an organization is of the project level. A place PlaceIn never gives holds
// no fact.
func placed(p records.Place) (string, []any) {
	const outside = "d.project = '' AND d.organization = ''"
	switch p.Level {
	case records.LevelUser:
		if p.Key != "" {
			return "0", nil
		}
		return "(d.level = ? OR " + outside + ")", []any{string(records.LevelUser)}
	case records.LevelOrganization:
		return "d.level = ? AND d.organization = ? AND d.organization != ''", []any{string(records.LevelOrganization), p.Key}
	case records.LevelProject:
		return "NOT (" + outside + ") AND d.level != ? AND NOT (d.level = ? AND d.organization != '') AND d.project = ?",
			[]any{string(records.LevelUser), string(records.LevelOrganization), p.Key}
	default:
		return "0", nil
	}
}
