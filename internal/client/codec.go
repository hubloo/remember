package client

import (
	"fmt"
	"mime"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// The media types of the API.
const (
	jsonType     = "application/json"
	protobufType = "application/x-protobuf"
)

// codec writes the requests of a client and reads the answers of the server.
type codec struct {
	mediaType string
	marshal   func(proto.Message) ([]byte, error)
	unmarshal func([]byte, proto.Message) error
}

// The codecs read every message ignoring the fields they do not know, so that the fields a newer
// server adds never fail an older client.
var (
	jsonCodec = codec{
		mediaType: jsonType,
		// The names of the schema, as the server writes them.
		marshal:   protojson.MarshalOptions{UseProtoNames: true}.Marshal,
		unmarshal: protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal,
	}
	protobufCodec = codec{
		mediaType: protobufType,
		marshal:   proto.Marshal,
		unmarshal: proto.UnmarshalOptions{DiscardUnknown: true}.Unmarshal,
	}
)

// codecOf returns the codec of an answer by its Content-Type, or fallback when it names none of
// the API.
func codecOf(contentType string, fallback codec) codec {
	mediaType, _, err := mime.ParseMediaType(contentType)
	switch {
	case err != nil:
		return fallback
	case mediaType == protobufType:
		return protobufCodec
	case mediaType == jsonType:
		return jsonCodec
	}
	return fallback
}

// decode reads data into m, an empty answer as the empty message.
func (c codec) decode(data []byte, m proto.Message) error {
	if len(data) == 0 {
		proto.Reset(m)
		return nil
	}
	// The error of the decoder is left out: it may quote the answer.
	if err := c.unmarshal(data, m); err != nil {
		return fmt.Errorf("%w: an answer that is no %s in %s", ErrUnexpectedAnswer, m.ProtoReflect().Descriptor().Name(), c.mediaType)
	}
	return nil
}

// Option tunes a client.
type Option func(*options)

type options struct {
	codec   codec
	checked bool
}

// WithProtobuf makes the client speak binary protobuf rather than JSON.
func WithProtobuf() Option {
	return func(o *options) { o.codec = protobufCodec }
}

// WithVersionChecked tells the client that an earlier client found that its server serves
// APIVersion: its calls do not read the version again, which saves a short process, such as a hook
// of the agent, a round trip to the server.
func WithVersionChecked() Option {
	return func(o *options) { o.checked = true }
}

// optionsOf returns the options of a client: JSON unless told otherwise.
func optionsOf(opts []Option) options {
	o := options{codec: jsonCodec}
	for _, opt := range opts {
		opt(&o)
	}
	return o
}
