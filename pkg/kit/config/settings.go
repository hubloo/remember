package config

import (
	"context"
	"fmt"
	"strings"

	"github.com/goccy/go-yaml/ast"
)

// Settings is a mapping of a configuration file kept as it is written, for the code that knows its
// keys to read it later: the settings of an implementation chosen by a type, which only that
// implementation knows (docs/conventions/architecture.md). Its zero value holds no key.
type Settings struct {
	// path is the file the settings are written in, empty for none.
	path    string
	mapping *ast.MappingNode
}

// UnmarshalYAML keeps the mapping, with the file it is written in and the line and the column of
// each of its keys.
func (s *Settings) UnmarshalYAML(ctx context.Context, node ast.Node) error {
	values, err := pairs(node)
	if err != nil {
		return err
	}
	*s = settingsOf(pathOf(ctx), node, values)
	return nil
}

// Decode fills v from the settings strictly, as LoadFile does: a key no field of v takes is
// refused, with the file it is written in, its line and its column.
func (s Settings) Decode(v any) (err error) {
	if s.mapping == nil {
		return nil
	}
	defer func() {
		if r := recover(); r != nil {
			err = invalid(s.path, fmt.Errorf("the settings cannot be read: %v", r))
		}
	}()
	if err := decodeNode(s.path, s.mapping, v); err != nil {
		return invalid(s.path, err)
	}
	return nil
}

// Typed is a section of a configuration file that names the implementation reading it: its type,
// and the settings of that type, every other key of the section, which the implementation
// registered for the type decodes (docs/conventions/architecture.md).
type Typed struct {
	// Type names the implementation; empty when the section names none.
	Type string
	// Settings are the keys of the section but type.
	Settings Settings
}

// UnmarshalYAML takes the type out of the section and keeps the other keys as its settings.
func (t *Typed) UnmarshalYAML(ctx context.Context, node ast.Node) error {
	values, err := pairs(node)
	if err != nil {
		return err
	}
	typed := Typed{}
	rest := make([]*ast.MappingValueNode, 0, len(values))
	for _, pair := range values {
		if pair.Key.GetToken().Value != "type" {
			rest = append(rest, pair)
			continue
		}
		if err := decodeNode(pathOf(ctx), pair.Value, &typed.Type); err != nil {
			return err
		}
	}
	typed.Settings = settingsOf(pathOf(ctx), node, rest)
	*t = typed
	return nil
}

// pairs are the keys and values of a mapping, none for null, refused with its line and column when
// node is anything else.
func pairs(node ast.Node) ([]*ast.MappingValueNode, error) {
	switch n := node.(type) {
	case *ast.MappingNode:
		return n.Values, nil
	case *ast.MappingValueNode:
		return []*ast.MappingValueNode{n}, nil
	case *ast.NullNode:
		return nil, nil
	}
	at := node.GetToken()
	return nil, fmt.Errorf("[%d:%d] settings are a mapping of keys and values, not a %s", at.Position.Line, at.Position.Column, strings.ToLower(node.Type().String()))
}

// settingsOf keeps values as the settings of the mapping node of the file at path, as it is
// written.
func settingsOf(path string, node ast.Node, values []*ast.MappingValueNode) Settings {
	flow := false
	if m, ok := node.(*ast.MappingNode); ok {
		flow = m.IsFlowStyle
	}
	return Settings{path: path, mapping: ast.Mapping(node.GetToken(), flow, values...)}
}
