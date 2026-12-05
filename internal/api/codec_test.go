package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	"github.com/hubloo/remember/internal/api"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// request returns a request of method on target with body, its headers given by pairs.
func request(method, target, body string, headers ...string) *http.Request {
	var r *http.Request
	if body == "" {
		r = httptest.NewRequestWithContext(context.Background(), method, target, http.NoBody)
	} else {
		r = httptest.NewRequestWithContext(context.Background(), method, target, strings.NewReader(body))
	}
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	return r
}

// syncBuffer is a buffer a logger of a test writes to.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// stalling is a body that fails once read, as one whose client went away.
type stalling struct{}

func (stalling) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestAnAnswerIsJSONWithTheNamesOfTheSchemaAndEveryField(t *testing.T) {
	rec := httptest.NewRecorder()

	api.WriteMessage(rec, request(http.MethodGet, "/v1/recalls/s1/3", ""), http.StatusCreated, &rememberv1.GetRecallResponse{
		State: rememberv1.RecallState_RECALL_STATE_READY,
		Items: []*rememberv1.RecallItem{{Id: 88123, Kind: rememberv1.Kind_KIND_FACT, FirstLine: "the tests run with make test"}},
	}, zerolog.Nop())

	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.Equal(t, api.ContentTypeJSON, rec.Header().Get("Content-Type"))
	assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	var body bytes.Buffer
	require.NoError(t, json.Compact(&body, rec.Body.Bytes()))
	for _, want := range []string{
		`"state":"RECALL_STATE_READY"`, `"id":"88123"`, `"kind":"KIND_FACT"`,
		`"first_line":"the tests run with make test"`, `"takeaway":""`, `"created_at":null`,
	} {
		assert.Contains(t, body.String(), want)
	}
}

func TestAnAnswerIsProtobufForARequestThatAcceptsIt(t *testing.T) {
	sent := &rememberv1.GetRecallResponse{State: rememberv1.RecallState_RECALL_STATE_EMPTY}
	rec := httptest.NewRecorder()

	api.WriteMessage(rec, request(http.MethodGet, "/v1/recalls/s1/3", "",
		"Accept", "application/json;q=0.5, application/x-protobuf; proto=remember.v1.GetRecallResponse"),
		http.StatusOK, sent, zerolog.Nop())

	assert.Equal(t, api.ContentTypeProtobuf, rec.Header().Get("Content-Type"))
	got := &rememberv1.GetRecallResponse{}
	require.NoError(t, proto.Unmarshal(rec.Body.Bytes(), got))
	assert.True(t, proto.Equal(sent, got))
}

func TestAnErrorIsWrittenInTheEncodingTheRequestAccepts(t *testing.T) {
	for accept, read := range map[string]func([]byte, proto.Message) error{
		"":                      protojson.Unmarshal,
		api.ContentTypeProtobuf: proto.Unmarshal,
	} {
		rec := httptest.NewRecorder()

		api.WriteError(rec, request(http.MethodGet, "/v1/recalls/s1/3", "", "Accept", accept), api.NotFound, "")

		assert.Equal(t, http.StatusNotFound, rec.Code, accept)
		got := &rememberv1.Error{}
		require.NoError(t, read(rec.Body.Bytes(), got), accept)
		assert.Equal(t, string(api.NotFound), got.GetCode(), accept)
		assert.Equal(t, "not found", got.GetMessage(), "the sentence of the code, when none is given")
	}
}

func TestAnAnswerThatCannotBeEncodedIsInternal(t *testing.T) {
	logs := &syncBuffer{}
	answer := &rememberv1.GetRecallResponse{Items: []*rememberv1.RecallItem{{Takeaway: "\xff"}}}

	for _, accept := range []string{api.ContentTypeJSON, api.ContentTypeProtobuf} {
		rec := httptest.NewRecorder()

		api.WriteMessage(rec, request(http.MethodGet, "/v1/recalls/s1/3", "", "Accept", accept), http.StatusOK, answer, zerolog.New(logs))

		assert.Equal(t, http.StatusInternalServerError, rec.Code, accept)
		assert.Equal(t, accept, rec.Header().Get("Content-Type"))
	}
	assert.Contains(t, logs.String(), "encode an answer")
}

func TestARequestIsReadInProtobufUnderItsMediaType(t *testing.T) {
	sent := &rememberv1.SubmitTurnsRequest{Turns: []*rememberv1.TurnTrace{{SessionId: "s1", TurnIndex: 2, Agent: "claude-code"}}}
	body, err := proto.Marshal(sent)
	require.NoError(t, err)
	got := &rememberv1.SubmitTurnsRequest{}

	require.NoError(t, api.Decode(httptest.NewRecorder(), request(http.MethodPost, "/v1/turns", string(body),
		"Content-Type", "application/x-protobuf; proto=remember.v1.SubmitTurnsRequest"), got, 1<<20))

	assert.True(t, proto.Equal(sent, got))
}

func TestAJSONRequestIgnoresWhatANewerClientAdds(t *testing.T) {
	got := &rememberv1.EndSessionRequest{}

	require.NoError(t, api.Decode(httptest.NewRecorder(), request(http.MethodPost, "/v1/sessions/s1/end",
		`{"agent":"claude-code","turn_count":4,"reason":"SESSION_END_REASON_LATER","mood":"calm","project":{"key":"github.com/golang/go","stars":1}}`),
		got, 1<<20))

	assert.Equal(t, "claude-code", got.GetAgent())
	assert.Equal(t, uint32(4), got.GetTurnCount())
	assert.Equal(t, "github.com/golang/go", got.GetProject().GetKey())
	assert.Equal(t, rememberv1.SessionEndReason_SESSION_END_REASON_UNSPECIFIED, got.GetReason(),
		"an enum value of a newer client is the unspecified one")
}

func TestAProtobufRequestIgnoresWhatANewerClientAdds(t *testing.T) {
	body, err := proto.Marshal(&rememberv1.SubmitTurnsRequest{Turns: []*rememberv1.TurnTrace{{SessionId: "s1"}}})
	require.NoError(t, err)
	body = protowire.AppendVarint(protowire.AppendTag(body, 99, protowire.VarintType), 7)
	got := &rememberv1.SubmitTurnsRequest{}

	require.NoError(t, api.Decode(httptest.NewRecorder(), request(http.MethodPost, "/v1/turns", string(body),
		"Content-Type", api.ContentTypeProtobuf), got, 1<<20))

	assert.Equal(t, "s1", got.GetTurns()[0].GetSessionId())
	assert.Empty(t, got.ProtoReflect().GetUnknown(), "the fields of a newer client are dropped")
}

func TestAnEmptyBodyIsAnEmptyRequest(t *testing.T) {
	for _, body := range []string{"", " \n"} {
		got := &rememberv1.SubmitTurnsRequest{}

		require.NoError(t, api.Decode(httptest.NewRecorder(), request(http.MethodPost, "/v1/turns", body), got, 1<<20))

		assert.Empty(t, got.GetTurns())
	}
}

func TestABodyThatDoesNotReadIsInvalidWithoutBeingQuoted(t *testing.T) {
	broken := request(http.MethodPost, "/v1/turns", "")
	broken.Body = io.NopCloser(stalling{})

	for name, r := range map[string]*http.Request{
		"json":     request(http.MethodPost, "/v1/turns", `{"turns":"the secret message of the user"}`),
		"protobuf": request(http.MethodPost, "/v1/turns", "\xff\xffthe secret message of the user", "Content-Type", api.ContentTypeProtobuf),
		"broken":   broken,
	} {
		err := api.Decode(httptest.NewRecorder(), r, &rememberv1.SubmitTurnsRequest{}, 1<<20)

		require.ErrorIs(t, err, api.ErrInvalidArgument, name)
		assert.NotContains(t, err.Error(), "secret", name)
	}
}

func TestABodyOverItsBoundIsRefusedBeforeItIsRead(t *testing.T) {
	rec := httptest.NewRecorder()

	err := api.Decode(rec, request(http.MethodPost, "/v1/turns", `{"turns":[{"a":1}]}`), &rememberv1.SubmitTurnsRequest{}, 16)

	require.ErrorIs(t, err, api.ErrPayloadTooLarge)
	require.EqualError(t, err, "the body holds 19 bytes, over the 16 of its route: PAYLOAD_TOO_LARGE")
	assert.Equal(t, "close", rec.Header().Get("Connection"), "the body left unread closes its connection")
}

func TestABodyOverItsBoundIsRefusedWhileItIsRead(t *testing.T) {
	rec := httptest.NewRecorder()
	r := request(http.MethodPost, "/v1/turns", `{"turns":[{"a":1}]}`)
	r.ContentLength = -1

	err := api.Decode(rec, r, &rememberv1.SubmitTurnsRequest{}, 16)

	require.ErrorIs(t, err, api.ErrPayloadTooLarge)
	require.EqualError(t, err, "the body is over the 16 bytes of its route: PAYLOAD_TOO_LARGE")
	assert.Equal(t, "close", rec.Header().Get("Connection"))
}
