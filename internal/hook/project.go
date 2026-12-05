package hook

import (
	"context"
	"strings"

	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/project"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// project returns the project of the session of r: the one its state keeps for its folder, else
// the one its folder tells, which the state keeps for the next hooks, unless the agent does not
// wait for this one: it may run once the end of the session forgot its state. A folder whose
// project cannot be told is no project.
func (h *Hooks) project(ctx context.Context, r *run) project.Project {
	folder := r.event.Folder
	s, err := h.readState(r.event.SessionID)
	if err != nil {
		r.warn(err, "read the state")
	}
	if s.Project != nil && s.Folder == folder {
		return *s.Project
	}
	p, err := h.projects.Identify(ctx, folder)
	if err != nil {
		r.warn(err, "identify the project")
		return project.Project{}
	}
	r.note(func(c zerolog.Context) zerolog.Context { return c.Bool("identified", true) })
	if h.async {
		return p
	}
	err = h.updateState(ctx, r.event.SessionID, func(s *state) bool {
		s.Folder, s.Project = folder, &p
		return true
	})
	if err != nil {
		r.warn(err, "keep the project")
	}
	return p
}

// refOf returns the reference of a project in the API, nil for no project.
func refOf(p project.Project) *rememberv1.ProjectRef {
	if p.IsZero() {
		return nil
	}
	// A folder names a project without a remote, and its name may not be UTF-8, which the API takes
	// alone.
	valid := func(s string) string { return strings.ToValidUTF8(s, "\uFFFD") }
	return &rememberv1.ProjectRef{Key: valid(p.Key), Organization: valid(p.Organization), Name: valid(p.Name)}
}
