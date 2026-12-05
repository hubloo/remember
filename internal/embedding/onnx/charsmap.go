package onnx

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// charsmap is the Precompiled normalizer of a tokenizer of SentencePiece origin: a double-array
// trie (darts-clone) of the byte sequences it rewrites, and the blob of what it rewrites them to,
// each ended by a zero byte.
type charsmap struct {
	units      []uint32
	normalized []byte
}

// parseCharsmap reads a precompiled charsmap: the size of the trie in bytes, the trie, then the
// blob of the rewritten strings.
func parseCharsmap(b []byte) (*charsmap, error) {
	if len(b) < 4 {
		return nil, errors.New("a precompiled charsmap shorter than its header")
	}
	size := binary.LittleEndian.Uint32(b)
	b = b[4:]
	if size%4 != 0 || uint64(size) > uint64(len(b)) || size == 0 {
		return nil, errors.New("a precompiled charsmap whose trie does not fit")
	}
	units := make([]uint32, size/4)
	for i := range units {
		units[i] = binary.LittleEndian.Uint32(b[4*i:])
	}
	return &charsmap{units: units, normalized: b[size:]}, nil
}

// The fields of a unit of the trie.
func hasLeaf(u uint32) bool     { return (u>>8)&1 == 1 }
func unitValue(u uint32) int    { return int(u & (1<<31 - 1)) }
func unitLabel(u uint32) uint32 { return u & (1<<31 | 0xFF) }
func unitOffset(u uint32) int   { return int((u >> 10) << ((u & (1 << 9)) >> 6)) }

// rewrite returns what the shortest key of the trie that starts chunk rewrites to, as
// SentencePiece looks a chunk up.
func (c *charsmap) rewrite(chunk string) (string, bool) {
	pos := unitOffset(c.units[0])
	for i := range len(chunk) {
		b := chunk[i]
		if b == 0 {
			return "", false
		}
		pos ^= int(b)
		if pos >= len(c.units) || unitLabel(c.units[pos]) != uint32(b) {
			return "", false
		}
		leaf := hasLeaf(c.units[pos])
		pos ^= unitOffset(c.units[pos])
		if leaf {
			if pos >= len(c.units) {
				return "", false
			}
			start := unitValue(c.units[pos])
			if start > len(c.normalized) {
				return "", false
			}
			end := bytes.IndexByte(c.normalized[start:], 0)
			if end < 0 {
				end = len(c.normalized) - start
			}
			return string(c.normalized[start : start+end]), true
		}
	}
	return "", false
}

// normalize rewrites s as the Precompiled normalizer of the tokenizers of Hugging Face does: a
// grapheme shorter than six bytes is looked up whole, any other character by character.
func (c *charsmap) normalize(s string) string {
	var out strings.Builder
	out.Grow(len(s))
	state := -1
	for len(s) > 0 {
		var grapheme string
		grapheme, s, _, state = uniseg.FirstGraphemeClusterInString(s, state)
		if len(grapheme) < 6 {
			if r, ok := c.rewrite(grapheme); ok {
				out.WriteString(r)
				continue
			}
		}
		for len(grapheme) > 0 {
			_, size := utf8.DecodeRuneInString(grapheme)
			if r, ok := c.rewrite(grapheme[:size]); ok {
				out.WriteString(r)
			} else {
				out.WriteString(grapheme[:size])
			}
			grapheme = grapheme[size:]
		}
	}
	return out.String()
}
