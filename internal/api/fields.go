package api

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"google.golang.org/protobuf/reflect/protoreflect"
)

// errUnknownField is returned for a name that is no field of a message, which a query ignores.
var errUnknownField = errors.New("UNKNOWN_FIELD")

// readQuery sets the fields of msg its query names, a name per field from msg (project.key), its
// value as text; a name of a repeated field given once per value. A name msg has no field for is
// ignored, so that a newer client still reaches an older server; a value that does not read is
// refused with ErrInvalidArgument, which never quotes it.
func readQuery(rawQuery string, msg protoreflect.Message) error {
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return fmt.Errorf("the query does not read: %w", ErrInvalidArgument)
	}
	for name, values := range query {
		if err := setField(msg, name, values); err != nil && !errors.Is(err, errUnknownField) {
			return err
		}
	}
	return nil
}

// fieldPath returns the fields name walks from md, its parts separated by dots, each the name of
// the schema or its JSON name; errUnknownField when one is no field. Every field but the last is
// a message, single.
func fieldPath(md protoreflect.MessageDescriptor, name string) ([]protoreflect.FieldDescriptor, error) {
	parts := strings.Split(name, ".")
	path := make([]protoreflect.FieldDescriptor, 0, len(parts))
	for i, part := range parts {
		fd := md.Fields().ByName(protoreflect.Name(part))
		if fd == nil {
			fd = md.Fields().ByJSONName(part)
		}
		if fd == nil {
			return nil, fmt.Errorf("%s has no field %s: %w", md.FullName(), name, errUnknownField)
		}
		path = append(path, fd)
		if i == len(parts)-1 {
			break
		}
		if fd.Message() == nil || fd.IsList() || fd.IsMap() {
			return nil, fmt.Errorf("the field %s goes through %s, which holds no single message: %w", name, part, ErrInvalidArgument)
		}
		md = fd.Message()
	}
	return path, nil
}

// leaf tells whether fd is a field a path or a query may set: a value, or a list of values, never
// a message nor a map.
func leaf(fd protoreflect.FieldDescriptor) bool {
	return fd.Message() == nil && !fd.IsMap()
}

// setField sets the field name of msg to values, one but for a repeated field.
func setField(msg protoreflect.Message, name string, values []string) error {
	path, err := fieldPath(msg.Descriptor(), name)
	if err != nil {
		return err
	}
	fd := path[len(path)-1]
	switch {
	case !leaf(fd):
		return fmt.Errorf("the field %s holds no value given as text: %w", name, ErrInvalidArgument)
	case !fd.IsList() && len(values) != 1:
		return fmt.Errorf("the field %s takes one value: %w", name, ErrInvalidArgument)
	}
	for _, step := range path[:len(path)-1] {
		msg = msg.Mutable(step).Message()
	}
	for _, text := range values {
		value, set, err := scalar(fd, text)
		if err != nil {
			return fmt.Errorf("the field %s is not a valid %s: %w", name, fd.Kind(), ErrInvalidArgument)
		}
		switch {
		case !set:
			continue
		case fd.IsList():
			msg.Mutable(fd).List().Append(value)
		default:
			msg.Set(fd, value)
		}
	}
	return nil
}

// scalar reads text as a value of fd, set false when it is none (enum). Bytes are base64, standard
// or URL, padded or not.
func scalar(fd protoreflect.FieldDescriptor, text string) (value protoreflect.Value, set bool, err error) {
	switch fd.Kind() {
	case protoreflect.StringKind:
		return protoreflect.ValueOfString(text), true, nil
	case protoreflect.BoolKind:
		v, err := strconv.ParseBool(text)
		return protoreflect.ValueOfBool(v), true, err
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		v, err := strconv.ParseInt(text, 10, 32)
		return protoreflect.ValueOfInt32(int32(v)), true, err
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		v, err := strconv.ParseInt(text, 10, 64)
		return protoreflect.ValueOfInt64(v), true, err
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		v, err := strconv.ParseUint(text, 10, 32)
		return protoreflect.ValueOfUint32(uint32(v)), true, err
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		v, err := strconv.ParseUint(text, 10, 64)
		return protoreflect.ValueOfUint64(v), true, err
	case protoreflect.FloatKind:
		v, err := strconv.ParseFloat(text, 32)
		return protoreflect.ValueOfFloat32(float32(v)), true, err
	case protoreflect.DoubleKind:
		v, err := strconv.ParseFloat(text, 64)
		return protoreflect.ValueOfFloat64(v), true, err
	case protoreflect.BytesKind:
		v, err := base64Bytes(text)
		return protoreflect.ValueOfBytes(v), true, err
	case protoreflect.EnumKind:
		return enum(fd.Enum(), text)
	case protoreflect.MessageKind, protoreflect.GroupKind:
	}
	return protoreflect.Value{}, false, fmt.Errorf("a field of kind %s: %w", fd.Kind(), ErrInvalidArgument)
}

// enum reads text as a value of ed: its name, or its number. A name ed does not know is no value,
// as JSON reads it, so that a newer client still reaches an older server.
func enum(ed protoreflect.EnumDescriptor, text string) (protoreflect.Value, bool, error) {
	if v := ed.Values().ByName(protoreflect.Name(text)); v != nil {
		return protoreflect.ValueOfEnum(v.Number()), true, nil
	}
	if number, err := strconv.ParseInt(text, 10, 32); err == nil {
		return protoreflect.ValueOfEnum(protoreflect.EnumNumber(number)), true, nil
	}
	return protoreflect.Value{}, false, nil
}

// base64Bytes reads text as base64, standard or URL, padded or not.
func base64Bytes(text string) ([]byte, error) {
	text = strings.TrimRight(text, "=")
	if strings.ContainsAny(text, "-_") {
		return base64.RawURLEncoding.DecodeString(text) //nolint:wrapcheck // setField says which field
	}
	return base64.RawStdEncoding.DecodeString(text) //nolint:wrapcheck // see above
}
