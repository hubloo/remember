package api

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/rs/zerolog"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

const (
	// ContentTypeProtobuf is the media type of binary protobuf: a request under it is read as such,
	// and a request that accepts it is answered in it.
	ContentTypeProtobuf = "application/x-protobuf"
	// ContentTypeJSON is the media type of JSON, the encoding of every other request and answer.
	ContentTypeJSON = "application/json"
)

var (
	// writeJSON writes the names of the schema and every field, set or not, so that a reader sees
	// the zero values too; an enum value is its name.
	writeJSON = protojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true}
	// readJSON ignores the fields and the enum values a newer client sends, so that it still
	// reaches an older server (docs/conventions/api-evolution.md).
	readJSON = protojson.UnmarshalOptions{DiscardUnknown: true}
	// readProtobuf ignores the fields of a newer client as well.
	readProtobuf = proto.UnmarshalOptions{DiscardUnknown: true}
)

// encoder writes the answers of the API in the encoding each request asks for.
type encoder struct {
	log zerolog.Logger
}

// accepts tells whether the Accept of r lists media, its parameters aside.
func accepts(r *http.Request, media string) bool {
	for _, value := range r.Header.Values("Accept") {
		for part := range strings.SplitSeq(value, ",") {
			if got, _, err := mime.ParseMediaType(strings.TrimSpace(part)); err == nil && got == media {
				return true
			}
		}
	}
	return false
}

// sends tells whether the body of r is of the media type media.
func sends(r *http.Request, media string) bool {
	got, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && got == media
}

// message writes msg with status: binary protobuf for a request that accepts it, JSON otherwise.
// A message that cannot be encoded, such as one with a string that is not UTF-8, is answered
// INTERNAL. Every answer of the API, a success, an error or a refusal, is written here, and names
// the versions of the API the server serves.
func (e encoder) message(w http.ResponseWriter, r *http.Request, status int, msg proto.Message) {
	body, contentType, err := encode(r, msg)
	if err != nil {
		e.log.Error().Err(err).Msg("encode an answer")
		// An Error of the API's own sentence always encodes.
		body, contentType, _ = encode(r, &rememberv1.Error{Code: string(Internal), Message: sentences[Internal]})
		status = Internal.Status()
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set(versionsHeader, servedVersions())
	w.WriteHeader(status)
	if _, err := w.Write(body); err != nil {
		e.log.Debug().Err(err).Msg("write an answer")
	}
}

// encode returns msg in the encoding r accepts, and its media type.
func encode(r *http.Request, msg proto.Message) ([]byte, string, error) {
	if accepts(r, ContentTypeProtobuf) {
		body, err := proto.Marshal(msg)
		return body, ContentTypeProtobuf, err //nolint:wrapcheck // message says what failed
	}
	body, err := writeJSON.Marshal(msg)
	return body, ContentTypeJSON, err //nolint:wrapcheck // see above
}

// error writes the Error of code, with its status and the sentence message, or the sentence of the
// code when message is empty.
func (e encoder) error(w http.ResponseWriter, r *http.Request, code Code, message string) {
	if message == "" {
		message = sentences[code]
	}
	e.message(w, r, code.Status(), &rememberv1.Error{Code: string(code), Message: message})
}

// decode reads the body of r into msg, limit bytes at most: binary protobuf under its media type,
// JSON otherwise, and an empty body as an empty message. A body over limit is refused before it is
// read when its length says so, while it is read otherwise, with ErrPayloadTooLarge; one that does
// not read with ErrInvalidArgument, whose sentence never quotes the body.
func decode(w http.ResponseWriter, r *http.Request, msg proto.Message, limit int64) error {
	// A body over the limit is left unread, or read in part: the connection that carries it closes
	// after the answer.
	if r.ContentLength > limit {
		w.Header().Set("Connection", "close")
		return fmt.Errorf("the body holds %d bytes, over the %d of its route: %w", r.ContentLength, limit, ErrPayloadTooLarge)
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
		w.Header().Set("Connection", "close")
		return fmt.Errorf("the body is over the %d bytes of its route: %w", limit, ErrPayloadTooLarge)
	}
	if err != nil {
		return fmt.Errorf("the body cannot be read: %w", ErrInvalidArgument)
	}
	name := msg.ProtoReflect().Descriptor().FullName()
	if sends(r, ContentTypeProtobuf) {
		if err := readProtobuf.Unmarshal(body, msg); err != nil {
			return fmt.Errorf("the body is not a %s in binary protobuf: %w", name, ErrInvalidArgument)
		}
		return nil
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return nil
	}
	if err := readJSON.Unmarshal(body, msg); err != nil {
		return fmt.Errorf("the body is not a %s in JSON: %w", name, ErrInvalidArgument)
	}
	return nil
}
