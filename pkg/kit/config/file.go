package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
)

// ErrInvalidFile is returned for a configuration file that is not one YAML document of the keys
// its struct takes: a syntax error, a key no field takes, a value of the wrong type. Its message
// says where, as [line:column], and never quotes the file, which may hold what was never meant to
// be written there.
var ErrInvalidFile = errors.New("INVALID_CONFIG_FILE")

// LoadFile fills a new T from the YAML file at path, as Parse does. A missing file gives the zero
// T, as an empty one does: the defaults of the caller stand.
func LoadFile[T any](path string) (T, error) {
	var cfg T
	data, err := os.ReadFile(path) //nolint:gosec // the configuration file its caller names
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, fmt.Errorf("read the configuration file: %w", err)
	}
	if err := decode(data, &cfg); err != nil {
		var zero T
		return zero, fmt.Errorf("%w: %s: %w", ErrInvalidFile, path, err)
	}
	return cfg, nil
}

// Parse fills a new T from YAML, through the yaml tags of its fields, strictly: a key no field
// takes, a value of the wrong type, a second document, a tag or an alias is refused, with its line
// and its column. Nothing, or nothing but comments, gives the zero T.
func Parse[T any](data []byte) (T, error) {
	var cfg T
	if err := decode(data, &cfg); err != nil {
		var zero T
		return zero, fmt.Errorf("%w: %w", ErrInvalidFile, err)
	}
	return cfg, nil
}

// decode reads one YAML document into v. It refuses tags (!!map), on which the decoder panics
// where it expects another kind of node, and aliases, which a part of the file kept as written
// could not resolve once apart from their anchor; a panic of the decoder on any other file is an
// invalid file too, never a crash.
func decode(data []byte, v any) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("the file cannot be read: %v", r)
		}
	}()
	tree, err := parser.ParseBytes(data, 0)
	if err != nil {
		return formatted(err)
	}
	if len(tree.Docs) > 1 {
		// A second document starts with its ---, which tells its line even when it is empty.
		at := tree.Docs[1].Start
		if at == nil {
			at = tree.Docs[1].GetToken()
		}
		return fmt.Errorf("[%d:%d] a configuration file is one YAML document", at.Position.Line, at.Position.Column)
	}
	if len(tree.Docs) == 0 || tree.Docs[0].Body == nil || tree.Docs[0].Body.Type() == ast.NullType {
		return nil
	}
	body := tree.Docs[0].Body
	for _, kind := range []struct {
		typ  ast.NodeType
		name string
	}{{ast.TagType, "tag"}, {ast.AliasType, "alias"}} {
		if nodes := ast.Filter(kind.typ, body); len(nodes) > 0 {
			at := nodes[0].GetToken()
			return fmt.Errorf("[%d:%d] %s: a configuration file takes no %s", at.Position.Line, at.Position.Column, at.Value, kind.name)
		}
	}
	return decodeNode(body, v)
}

// decodeNode reads node into v strictly: a key no field of v takes is an error.
func decodeNode(node ast.Node, v any) error {
	if err := yaml.NodeToValue(node, v, yaml.DisallowUnknownField()); err != nil {
		return formatted(err)
	}
	return nil
}

// formatted is err as [line:column] and its message, without the lines of the file around it.
func formatted(err error) error {
	return errors.New(yaml.FormatError(err, false, false))
}
