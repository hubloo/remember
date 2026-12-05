package hook

import (
	"fmt"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// The kinds of the records of a queue, the first byte of a record, before the JSON of its message:
// a turn to submit, or the end of its session, sent once every turn before it is.
const (
	turnRecord byte = 't'
	endRecord  byte = 'e'
)

// record is a record of a queue as it reads: one of a turn or an end, or neither for a record this
// version of Remember cannot read.
type record struct {
	turn *rememberv1.TurnTrace
	end  *rememberv1.EndSessionRequest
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

// decode reads a record; one it cannot read is neither a turn nor an end.
func decode(data []byte) record {
	if len(data) == 0 {
		return record{}
	}
	options := protojson.UnmarshalOptions{DiscardUnknown: true}
	body := data[1:]
	switch data[0] {
	case turnRecord:
		turn := &rememberv1.TurnTrace{}
		if options.Unmarshal(body, turn) == nil {
			return record{turn: turn, size: len(body)}
		}
	case endRecord:
		end := &rememberv1.EndSessionRequest{}
		if options.Unmarshal(body, end) == nil {
			return record{end: end, size: len(body)}
		}
	}
	return record{}
}
