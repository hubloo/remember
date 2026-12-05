package claudecode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
)

// errNotAnObject is returned for a JSON value that should be an object and is not.
var errNotAnObject = errors.New("not a JSON object")

// member is a key of a JSON object and its value, as written.
type member struct {
	key   string
	value json.RawMessage
}

// object is a JSON object that keeps the order of its keys and their values as written, so that
// rewriting a file of settings changes only what Remember changes.
type object []member

func (o *object) UnmarshalJSON(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	open, err := decoder.Token()
	if err != nil {
		return fmt.Errorf("read the object: %w", err)
	}
	if open != json.Delim('{') {
		return errNotAnObject
	}
	members := object{}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return fmt.Errorf("read a key: %w", err)
		}
		key, _ := token.(string)
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return fmt.Errorf("read the value of %q: %w", key, err)
		}
		members = append(members, member{key: key, value: value})
	}
	*o = members
	return nil
}

func (o object) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		key, err := marshal(m.key)
		if err != nil {
			return nil, err
		}
		b.Write(key)
		b.WriteByte(':')
		b.Write(m.value)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// get returns the value of a key.
func (o object) get(key string) (json.RawMessage, bool) {
	for _, m := range o {
		if m.key == key {
			return m.value, true
		}
	}
	return nil, false
}

// set replaces the value of a key where it is, or adds the key at the end.
func (o *object) set(key string, value json.RawMessage) {
	for i, m := range *o {
		if m.key == key {
			(*o)[i].value = value
			return
		}
	}
	*o = append(*o, member{key: key, value: value})
}

// setValue sets a key to a value written as JSON.
func (o *object) setValue(key string, value any) error {
	data, err := marshal(value)
	if err != nil {
		return err
	}
	o.set(key, data)
	return nil
}

// remove removes a key.
func (o *object) remove(key string) {
	kept := (*o)[:0]
	for _, m := range *o {
		if m.key != key {
			kept = append(kept, m)
		}
	}
	*o = kept
}

// asObject reads a JSON object; false when the value is not one, which is then kept as it is.
func asObject(raw json.RawMessage) (object, bool) {
	var o object
	if json.Unmarshal(raw, &o) != nil {
		return nil, false
	}
	return o, true
}

// same says whether two JSON values are equal, whatever their spacing and the order of their keys.
func same(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	return reflect.DeepEqual(x, y)
}
