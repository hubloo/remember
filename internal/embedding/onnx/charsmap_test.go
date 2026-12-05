package onnx

import (
	"encoding/binary"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// buildCharsmap lays rewrites out as a precompiled charsmap of SentencePiece: a double-array trie
// of the keys, each node at the base of its parent xor its byte, its children from a base of its
// own, a key ending at a node marked by a leaf at its base, whose value is the offset of the
// rewrite in the blob after the trie, ended by a zero byte.
func buildCharsmap(t *testing.T, rewrites map[string]string) []byte {
	t.Helper()
	type trieNode struct {
		children map[byte]*trieNode
		leaf     bool
		value    int
	}
	root := &trieNode{children: map[byte]*trieNode{}}
	var blob []byte
	keys := make([]string, 0, len(rewrites))
	for k := range rewrites {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		n := root
		for i := range len(k) {
			child, ok := n.children[k[i]]
			if !ok {
				child = &trieNode{children: map[byte]*trieNode{}}
				n.children[k[i]] = child
			}
			n = child
		}
		n.leaf, n.value = true, len(blob)
		blob = append(append(blob, rewrites[k]...), 0)
	}
	units := map[int]uint32{}
	used := map[int]bool{0: true}
	bases := map[int]bool{}
	var place func(n *trieNode, pos int, label byte)
	place = func(n *trieNode, pos int, label byte) {
		labels := slices.Sorted(func(yield func(byte) bool) {
			for c := range n.children {
				if !yield(c) {
					return
				}
			}
		})
		base := 1
		for ; ; base++ {
			free := !bases[base] && (!n.leaf || !used[base])
			for _, c := range labels {
				free = free && !used[base^int(c)]
			}
			if free {
				break
			}
		}
		bases[base] = true
		unit := uint32(pos^base)<<10 | uint32(label) //nolint:gosec // a small test trie
		if n.leaf {
			unit |= 1 << 8
			units[base] = uint32(n.value) | 1<<31 //nolint:gosec // a small test blob
			used[base] = true
		}
		units[pos] = unit
		for _, c := range labels {
			used[base^int(c)] = true
		}
		for _, c := range labels {
			place(n.children[c], base^int(c), c)
		}
	}
	place(root, 0, 0)
	size := 0
	for pos := range units {
		size = max(size, pos+1)
	}
	out := binary.LittleEndian.AppendUint32(nil, uint32(4*size)) //nolint:gosec // a small test trie
	for pos := range size {
		out = binary.LittleEndian.AppendUint32(out, units[pos])
	}
	return append(out, blob...)
}

func testCharsmap(t *testing.T) *charsmap {
	t.Helper()
	m, err := parseCharsmap(buildCharsmap(t, map[string]string{
		" ":    " ",
		"ﬁ":    "fi",
		"\x07": "",
		"é":   "é",
		"\r":   " ",
		"A":    "a",
		"AB":   "ab",
		"👍":    "+1",
	}))
	require.NoError(t, err)
	return m
}

func TestCharsmapRewritesTheShortestKeyStartingAChunk(t *testing.T) {
	m := testCharsmap(t)
	for chunk, want := range map[string]string{"A": "a", "AB": "a", "ﬁ": "fi", "\x07": "", "é": "é"} {
		got, ok := m.rewrite(chunk)
		assert.True(t, ok, "%q", chunk)
		assert.Equal(t, want, got, "%q", chunk)
	}
	for _, chunk := range []string{"B", "e", "\x00A", "z", "¡"} {
		_, ok := m.rewrite(chunk)
		assert.False(t, ok, "%q", chunk)
	}
}

func TestCharsmapNormalizesGraphemes(t *testing.T) {
	m := testCharsmap(t)
	for in, want := range map[string]string{
		"a b":          "a b",
		"ﬁne":          "fine",
		"x\x07y":       "xy",
		"café":        "café",
		"line\r\nnext": "line next",
		"AB":           "aB",
		"👍🏽 ok":        "+1🏽 ok",
		"untouched":    "untouched",
		"":             "",
	} {
		assert.Equal(t, want, m.normalize(in), "%q", in)
	}
}

func TestParseCharsmapRefusesAMalformedOne(t *testing.T) {
	for name, b := range map[string][]byte{
		"no header":          {1, 0},
		"an empty trie":      {0, 0, 0, 0},
		"a trie too long":    {8, 0, 0, 0, 1, 0, 0, 0},
		"a size not by four": {3, 0, 0, 0, 1, 0, 0},
	} {
		_, err := parseCharsmap(b)
		require.Error(t, err, name)
	}
}

func TestCharsmapSurvivesACorruptTrie(t *testing.T) {
	// The root sends every byte past the end of the trie.
	m, err := parseCharsmap([]byte{4, 0, 0, 0, 0, 0xfc, 0xff, 0x7f})
	require.NoError(t, err)
	assert.Equal(t, "abc", m.normalize("abc"))

	// A leaf whose value is past the blob, and one whose rewrite has no end.
	m = &charsmap{units: []uint32{('a' ^ 1) << 10, 'a' | 1<<8 | (1^2)<<10, 1<<31 | 100}, normalized: []byte("x")}
	_, ok := m.rewrite("a")
	assert.False(t, ok)
	m.units[2] = 1 << 31
	got, ok := m.rewrite("a")
	assert.True(t, ok)
	assert.Equal(t, "x", got)
}
