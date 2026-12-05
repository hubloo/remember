package client

import (
	"fmt"
	"mime"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// jsonType is the media type of the API.
const jsonType = "application/json"

// codec writes the requests of a client and reads the answers of the server.
type codec struct {
	mediaType string
	marshal   func(proto.Message) ([]byte, error)
	unmarshal func([]byte, proto.Message) error
}

// jsonCodec reads every message ignoring the fields it does not know, so that the fields a newer
// server adds never fail an older client.
var jsonCodec = codec{
	mediaType: jsonType,
	// The names of the schema, as the server writes them.
	marshal:   protojson.MarshalOptions{UseProtoNames: true}.Marshal,
	unmarshal: protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal,
}

// codecOf returns the codec of an answer by its Content-Type, or fallback when it names none of
// the API.
func codecOf(contentType string, fallback codec) codec {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err == nil && mediaType == jsonType {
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
