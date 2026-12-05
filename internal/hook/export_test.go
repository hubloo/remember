package hook

import (
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// TurnRecord returns the record of a queue that holds trace.
func TurnRecord(trace *rememberv1.TurnTrace) []byte {
	data, err := encode(turnRecord, trace)
	if err != nil {
		panic(err)
	}
	return data
}
