package api_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/hubloo/remember/internal/api"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

func TestTheQueryGivesTheFieldsOfARequest(t *testing.T) {
	got := &rememberv1.GetRecapRequest{}

	require.NoError(t, api.ReadQuery(
		"project.key=github.com/golang/go&project.organization=github.com%2Fgolang&project.name=go&project.stars=3&later=1",
		got.ProtoReflect()))

	assert.True(t, proto.Equal(&rememberv1.ProjectRef{
		Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go",
	}, got.GetProject()), "the names a newer client adds are ignored")
}

func TestAQueryThatDoesNotReadIsInvalidWithoutBeingQuoted(t *testing.T) {
	for query, refusal := range map[string]string{
		"turn_index=secret":         "the field turn_index is not a valid uint32: INVALID_ARGUMENT",
		"turn_index=4294967296":     "the field turn_index is not a valid uint32: INVALID_ARGUMENT",
		"session_id=a&session_id=b": "the field session_id takes one value: INVALID_ARGUMENT",
		"turn_index=%zz":            "the query does not read: INVALID_ARGUMENT",
	} {
		err := api.ReadQuery(query, (&rememberv1.GetRecallRequest{}).ProtoReflect())

		require.EqualError(t, err, refusal, query)
	}
}

func TestSetFieldReadsEveryKindOfValue(t *testing.T) {
	for name, c := range map[string]struct {
		msg    proto.Message
		field  string
		values []string
		want   proto.Message
	}{
		"string":           {&wrapperspb.StringValue{}, "value", []string{"go"}, wrapperspb.String("go")},
		"bool":             {&wrapperspb.BoolValue{}, "value", []string{"true"}, wrapperspb.Bool(true)},
		"int32":            {&wrapperspb.Int32Value{}, "value", []string{"-7"}, wrapperspb.Int32(-7)},
		"int64":            {&wrapperspb.Int64Value{}, "value", []string{"-7"}, wrapperspb.Int64(-7)},
		"uint32":           {&wrapperspb.UInt32Value{}, "value", []string{"7"}, wrapperspb.UInt32(7)},
		"uint64":           {&wrapperspb.UInt64Value{}, "value", []string{"18446744073709551615"}, wrapperspb.UInt64(18446744073709551615)},
		"float":            {&wrapperspb.FloatValue{}, "value", []string{"1.5"}, wrapperspb.Float(1.5)},
		"double":           {&wrapperspb.DoubleValue{}, "value", []string{"1.5"}, wrapperspb.Double(1.5)},
		"bytes":            {&wrapperspb.BytesValue{}, "value", []string{"+/8="}, wrapperspb.Bytes([]byte{0xfb, 0xff})},
		"bytes, url":       {&wrapperspb.BytesValue{}, "value", []string{"-_8"}, wrapperspb.Bytes([]byte{0xfb, 0xff})},
		"enum by name":     {&rememberv1.RestoredRecord{}, "kind", []string{"KIND_FACT"}, &rememberv1.RestoredRecord{Kind: rememberv1.Kind_KIND_FACT}},
		"enum by number":   {&rememberv1.RestoredRecord{}, "kind", []string{"9"}, &rememberv1.RestoredRecord{Kind: rememberv1.Kind(9)}},
		"enum of later":    {&rememberv1.RestoredRecord{}, "kind", []string{"KIND_LATER"}, &rememberv1.RestoredRecord{}},
		"json name":        {&rememberv1.RestoredRecord{}, "sessionId", []string{"s1"}, &rememberv1.RestoredRecord{SessionId: "s1"}},
		"nested":           {&rememberv1.RestoredRecord{}, "project.name", []string{"go"}, &rememberv1.RestoredRecord{Project: &rememberv1.ProjectRef{Name: "go"}}},
		"repeated":         {&rememberv1.GetRequest{}, "ids", []string{"1", "2"}, &rememberv1.GetRequest{Ids: []uint64{1, 2}}},
		"repeated strings": {&rememberv1.StartRecallRequest{}, "session_so_far", []string{"a"}, &rememberv1.StartRecallRequest{SessionSoFar: []string{"a"}}},
	} {
		msg := proto.Clone(c.msg)

		require.NoError(t, api.SetField(msg.ProtoReflect(), c.field, c.values), name)

		assert.True(t, proto.Equal(c.want, msg), "%s: %v", name, msg)
	}
}

func TestSetFieldRefusesWhatItCannotSet(t *testing.T) {
	for name, c := range map[string]struct {
		msg    proto.Message
		field  string
		values []string
	}{
		"a bool":                 {&wrapperspb.BoolValue{}, "value", []string{"maybe"}},
		"an int32 too large":     {&wrapperspb.Int32Value{}, "value", []string{"2147483648"}},
		"a float":                {&wrapperspb.FloatValue{}, "value", []string{"one"}},
		"bytes":                  {&wrapperspb.BytesValue{}, "value", []string{"!"}},
		"a map":                  {&structpb.Struct{}, "fields", []string{"a"}},
		"a message":              {&rememberv1.RestoredRecord{}, "created_at", []string{"2026-12-05T09:30:00Z"}},
		"through a list":         {&rememberv1.SearchResponse{}, "known_projects.key", []string{"go"}},
		"through a value":        {&rememberv1.RestoredRecord{}, "text.size", []string{"1"}},
		"twice":                  {&rememberv1.RestoredRecord{}, "text", []string{"a", "b"}},
		"none":                   {&rememberv1.RestoredRecord{}, "text", nil},
		"a list with a stranger": {&rememberv1.GetRequest{}, "ids", []string{"1", "two"}},
	} {
		msg := proto.Clone(c.msg)

		err := api.SetField(msg.ProtoReflect(), c.field, c.values)

		require.ErrorIs(t, err, api.ErrInvalidArgument, name)
		assert.NotContains(t, err.Error(), "maybe", name)
	}
}

func TestSetFieldTellsANameThatIsNoField(t *testing.T) {
	for _, name := range []string{"later", "project.later", "later.key"} {
		msg := &rememberv1.RestoredRecord{}

		require.ErrorIs(t, api.SetField(msg.ProtoReflect(), name, []string{"1"}), api.ErrUnknownField, name)
		assert.Nil(t, msg.GetProject(), "a name that is no field changes nothing")
	}
}
