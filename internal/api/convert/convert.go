// Package convert maps the messages of the schema (pkg/gen/remember/v1) to the types of the domains
// and back, for the routes of every service: the projects, the times, the ids, and the values of
// the enums the records share.
package convert

import (
	"fmt"
	"math"
	"path"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/project"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// folderPrefix starts the key of a project that is a folder without a remote, followed by its name.
const folderPrefix = "folder:"

// Project returns the project ref names: the zero Project for none, and for a ref without a key,
// which names no project.
func Project(ref *rememberv1.ProjectRef) project.Project {
	if ref.GetKey() == "" {
		return project.Project{}
	}
	return project.Project{Key: ref.GetKey(), Organization: ref.GetOrganization(), Name: ref.GetName()}
}

// ProjectRef returns the ref of p: nil for the zero Project. A project known by its key alone, as
// the index keeps it, gets the name its key tells: the name of a folder, the last segment of the
// path of a repository.
func ProjectRef(p project.Project) *rememberv1.ProjectRef {
	if p.Key == "" {
		return nil
	}
	name := p.Name
	if name == "" {
		name = nameOf(p.Key)
	}
	return &rememberv1.ProjectRef{Key: p.Key, Organization: p.Organization, Name: name}
}

// nameOf returns the name the key of a project tells.
func nameOf(key string) string {
	if name, ok := strings.CutPrefix(key, folderPrefix); ok {
		return name
	}
	return path.Base(key)
}

// Time returns the time of ts, the zero time for none. A ts out of the range of a Timestamp, which
// the binary encoding lets through, is refused by the name of its field.
func Time(ts *timestamppb.Timestamp, field string) (time.Time, error) {
	if ts == nil {
		return time.Time{}, nil
	}
	if err := ts.CheckValid(); err != nil {
		return time.Time{}, fmt.Errorf("%w: the field %s is not a valid time", api.ErrInvalidArgument, field)
	}
	return ts.AsTime(), nil
}

// Timestamp returns t as a Timestamp: nil for the zero time, which is no time.
func Timestamp(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

// ID returns the id of the schema as the domains hold it; false for one over the ids the server
// ever gives, which names no record.
func ID(id uint64) (int64, bool) {
	if id > math.MaxInt64 {
		return 0, false
	}
	return int64(id), true
}

// WireID returns an id of a domain as the schema carries it. The ids the server gives are
// positive: anything else is no id, 0.
func WireID(id int64) uint64 {
	if id < 0 {
		return 0
	}
	return uint64(id)
}

// WireIDs returns ids of a domain as the schema carries them.
func WireIDs(ids []int64) []uint64 {
	if len(ids) == 0 {
		return nil
	}
	wire := make([]uint64, len(ids))
	for i, id := range ids {
		wire[i] = WireID(id)
	}
	return wire
}
