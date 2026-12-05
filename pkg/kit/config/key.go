package config

import (
	"cmp"
	"fmt"

	"github.com/goccy/go-yaml/ast"
)

// Key is a key of a mapping of a configuration file and where the file writes it. A map keyed by
// Key lets the check of the names a file gives say where a name it refuses is written, without
// quoting it.
type Key struct {
	// Name is the key as written, unquoted.
	Name string
	// Line is the line the key is written on, from 1; zero for a key no file wrote.
	Line int
	// Column is the column the key starts at, from 1; zero for a key no file wrote.
	Column int
}

// UnmarshalYAML keeps the key and where it is written. The parser refuses a key that is no scalar
// before it.
func (k *Key) UnmarshalYAML(node ast.Node) error {
	if anchor, ok := node.(*ast.AnchorNode); ok {
		node = anchor.Value
	}
	at := node.GetToken().Position
	*k = Key{Name: node.GetToken().Value, Line: at.Line, Column: at.Column}
	return nil
}

// Position is where the key is written, as [line:column], as the errors of a file say it.
func (k Key) Position() string {
	return fmt.Sprintf("[%d:%d]", k.Line, k.Column)
}

// Compare orders k and other by where they are written, for a check to report the first problem
// of a file.
func (k Key) Compare(other Key) int {
	return cmp.Or(cmp.Compare(k.Line, other.Line), cmp.Compare(k.Column, other.Column), cmp.Compare(k.Name, other.Name))
}
