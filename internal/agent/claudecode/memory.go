package claudecode

import (
	"encoding/json"
	"strings"
)

// says is what a value of memoryVariable says of the memory of Claude Code.
type says int

const (
	// saysNothing leaves the memory to memoryKey: the variable is unset, or of a value Claude Code
	// does not read as on or off, an empty one included.
	saysNothing says = iota
	// saysOff turns the memory off, whatever memoryKey says.
	saysOff
	// saysOn turns the memory on, whatever memoryKey says.
	saysOn
)

// variableSays reads a value of memoryVariable as Claude Code reads it: trimmed and in any case,
// 1, true, yes and on turn the memory off, and 0, false, no and off turn it on. A value that is not
// a string, which Remember never writes there, says nothing it counts on.
func variableSays(raw json.RawMessage) says {
	var value string
	if raw == nil || json.Unmarshal(raw, &value) != nil {
		return saysNothing
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return saysOff
	case "0", "false", "no", "off":
		return saysOn
	default:
		return saysNothing
	}
}

// memoryLeft names the settings that turn the memory off as Setup sets them, by their path in the
// settings: those Remove leaves without the record of what they were before Setup.
func memoryLeft(settings *jsonFile) ([]string, error) {
	var left []string
	memory, ok, err := settings.lookup(memoryKey)
	if err != nil {
		return nil, err
	}
	if ok && same(memory, memoryOff) {
		left = append(left, strings.Join(memoryKey, "."))
	}
	variable, _, err := settings.lookup(memoryVariable)
	if err != nil {
		return nil, err
	}
	if variableSays(variable) == saysOff {
		left = append(left, strings.Join(memoryVariable, "."))
	}
	return left, nil
}
