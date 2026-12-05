package convert_test

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/api/convert"
	"github.com/hubloo/remember/internal/project"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// golang is a project of a repository.
var golang = project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}

func TestProjectReadsARef(t *testing.T) {
	ref := &rememberv1.ProjectRef{Key: golang.Key, Organization: golang.Organization, Name: golang.Name}

	assert.Equal(t, golang, convert.Project(ref))
}

func TestProjectIsNoneForARefWithoutAKey(t *testing.T) {
	assert.True(t, convert.Project(nil).IsZero())
	assert.True(t, convert.Project(&rememberv1.ProjectRef{Name: "go"}).IsZero(), "a name alone names no project")
}

func TestProjectRefCarriesAProject(t *testing.T) {
	got := convert.ProjectRef(golang)

	assert.Equal(t, "github.com/golang/go", got.GetKey())
	assert.Equal(t, "github.com/golang", got.GetOrganization())
	assert.Equal(t, "go", got.GetName())
}

func TestProjectRefIsNilForNoProject(t *testing.T) {
	assert.Nil(t, convert.ProjectRef(project.Project{}))
}

func TestProjectRefNamesAProjectKnownByItsKeyAlone(t *testing.T) {
	for key, name := range map[string]string{
		"github.com/golang/go":         "go",
		"gitlab.com/group/sub/project": "project",
		"folder:notes":                 "notes",
	} {
		assert.Equal(t, name, convert.ProjectRef(project.Project{Key: key}).GetName(), key)
	}
}

func TestTimeReadsATimestamp(t *testing.T) {
	at := time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC)

	got, err := convert.Time(timestamppb.New(at), "started_at")

	require.NoError(t, err)
	assert.True(t, at.Equal(got))
}

func TestTimeIsZeroForNone(t *testing.T) {
	got, err := convert.Time(nil, "started_at")

	require.NoError(t, err)
	assert.True(t, got.IsZero())
}

func TestTimeRefusesATimestampOutOfRangeByTheNameOfItsField(t *testing.T) {
	_, err := convert.Time(&timestamppb.Timestamp{Seconds: math.MaxInt64}, "ended_at")

	require.ErrorIs(t, err, api.ErrInvalidArgument)
	assert.ErrorContains(t, err, "the field ended_at is not a valid time")
}

func TestTimestampCarriesATime(t *testing.T) {
	at := time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC)

	assert.True(t, at.Equal(convert.Timestamp(at).AsTime()))
	assert.Nil(t, convert.Timestamp(time.Time{}), "the zero time is no time")
}

func TestIDReadsTheIdsTheServerGives(t *testing.T) {
	got, ok := convert.ID(88123)
	assert.True(t, ok)
	assert.Equal(t, int64(88123), got)

	_, ok = convert.ID(math.MaxInt64 + 1)
	assert.False(t, ok, "an id over those the server gives names no record")
}

func TestWireIDCarriesAnID(t *testing.T) {
	assert.Equal(t, uint64(88123), convert.WireID(88123))
	assert.Equal(t, uint64(0), convert.WireID(-1), "a negative id is no id")
	assert.Equal(t, []uint64{1, 2}, convert.WireIDs([]int64{1, 2}))
	assert.Nil(t, convert.WireIDs(nil))
}
