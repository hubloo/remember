package hook

import (
	"fmt"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// turnRecord is the kind of the record of a turn to submit: the first byte of a record, before the
// JSON of its message.
const turnRecord byte = 't'

// record is a record of a queue as it reads: the trace of a turn, or none for a record this version
// of Remember cannot read.
type record struct {
	turn *rememberv1.TurnTrace
	// size is the size of the JSON of the message.
	size int
}

// encode returns the record of kind holding m.
func encode(kind byte, m proto.Message) ([]byte, error) {
	data, err := protojson.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("encode the record: %w", err)
	}
	return append([]byte{kind}, data...), nil
}

// decode reads a record; one it cannot read is none.
func decode(data []byte) record {
	if len(data) == 0 {
		return record{}
	}
	options := protojson.UnmarshalOptions{DiscardUnknown: true}
	body := data[1:]
	if data[0] == turnRecord {
		turn := &rememberv1.TurnTrace{}
		if options.Unmarshal(body, turn) == nil {
			return record{turn: turn, size: len(body)}
		}
	}
	return record{}
}
