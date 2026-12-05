package onnx

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tinyVocabulary is the vocabulary of the tokenizer of the tests, its ids its indices.
var tinyVocabulary = [][2]any{
	{"<s>", 0.0},
	{"<pad>", 0.0},
	{"</s>", 0.0},
	{"<unk>", 0.0},
	{"▁", -2.0},
	{"▁hello", -1.0},
	{"▁world", -1.5},
	{"▁hel", -3.0},
	{"lo", -3.0},
	{"▁wor", -3.0},
	{"ld", -3.0},
	{"▁fine", -2.0},
	{"▁café", -2.0},
	{"a", -4.0},
	{"b", -4.0},
	{"ab", -5.0},
	{"▁a", -2.5},
	{"▁b", -3.0},
	{"x", -6.0},
}

// tinyTokenizer returns the content of a tokenizer.json laid out as the one of bge-m3, with
// tinyVocabulary, a charsmap of a few rewrites, and two tokens that take the whitespace next to
// them: <mask> on its left, <sep> on its right.
func tinyTokenizer(t *testing.T) map[string]any {
	t.Helper()
	return map[string]any{
		"added_tokens": []map[string]any{
			{"id": 0, "content": "<s>", "special": true},
			{"id": 1, "content": "<pad>", "special": true},
			{"id": 2, "content": "</s>", "special": true},
			{"id": 3, "content": "<unk>", "special": true},
			{"id": 19, "content": "<mask>", "lstrip": true, "special": true},
			{"id": 20, "content": "<sep>", "rstrip": true, "special": true},
		},
		"normalizer": map[string]any{"type": "Sequence", "normalizers": []map[string]any{
			{"type": "Precompiled", "precompiled_charsmap": buildCharsmap(t, map[string]string{"ﬁ": "fi", "é": "é", " ": " ", "\x07": ""})},
			{"type": "Replace", "pattern": map[string]any{"Regex": " {2,}"}, "content": " "},
		}},
		"pre_tokenizer": map[string]any{"type": "Metaspace", "replacement": "▁", "add_prefix_space": true},
		"post_processor": map[string]any{
			"type": "TemplateProcessing",
			"single": []map[string]any{
				{"SpecialToken": map[string]any{"id": "<s>"}}, {"Sequence": map[string]any{"id": "A"}}, {"SpecialToken": map[string]any{"id": "</s>"}},
			},
			"special_tokens": map[string]any{"<s>": map[string]any{"ids": []int{0}}, "</s>": map[string]any{"ids": []int{2}}},
		},
		"model": map[string]any{"type": "Unigram", "unk_id": 3, "vocab": tinyVocabulary, "byte_fallback": false},
	}
}

func parseTiny(t *testing.T, tokenizerJSON map[string]any) (*tokenizer, error) {
	t.Helper()
	b, err := json.Marshal(tokenizerJSON)
	require.NoError(t, err)
	return parseTokenizer(b)
}

// writeTinyTokenizer writes the tokenizer of the tests as a tokenizer.json in a folder of the test.
func writeTinyTokenizer(t *testing.T) string {
	t.Helper()
	b, err := json.Marshal(tinyTokenizer(t))
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "tokenizer.json")
	require.NoError(t, os.WriteFile(path, b, 0o600))
	return path
}

func TestTokenizerEncodes(t *testing.T) {
	tok, err := loadTokenizer(writeTinyTokenizer(t))
	require.NoError(t, err)
	for text, want := range map[string][]int64{
		"hello world":        {0, 5, 6, 2},
		"  hello \t world\n": {0, 5, 6, 2},
		"":                   {0, 2},
		" \n ":               {0, 2},
		"ab":                 {0, 16, 14, 2},
		"hello zz":           {0, 5, 4, 3, 2},
		"ﬁne":                {0, 11, 2},
		"café":              {0, 12, 2},
		"hello world":        {0, 5, 6, 2},
		"hel\x07lo":          {0, 5, 2},
		"x<mask>y":           {0, 4, 18, 19, 4, 3, 2},
		"a   <mask> b":       {0, 16, 19, 17, 2},
		"<sep>   b":          {0, 20, 17, 2},
		"a▁b":                {0, 16, 17, 2},
		"<s>hello":           {0, 0, 5, 2},
		"<<mask>":            {0, 4, 3, 19, 2},
		"hellozz world":      {0, 5, 3, 6, 2},
	} {
		assert.Equal(t, want, tok.encode(text, 64), "%q", text)
	}
}

func TestTokenizerKeepsTheEndOfTheTemplate(t *testing.T) {
	tok, err := parseTiny(t, tinyTokenizer(t))
	require.NoError(t, err)
	assert.Equal(t, []int64{0, 5, 5, 2}, tok.encode("hello hello hello hello", 4))
	assert.Equal(t, []int64{0, 7, 2}, tok.encode("hel hello", 3))
	assert.Equal(t, []int64{0, 19, 2}, tok.encode("<mask> hello <mask>", 3))
	assert.Equal(t, []int64{0, 2}, tok.encode("hello", 2))
}

func TestTokenizerReadsAPrecompiledNormalizerAlone(t *testing.T) {
	f := tinyTokenizer(t)
	f["normalizer"] = f["normalizer"].(map[string]any)["normalizers"].([]map[string]any)[0] //nolint:forcetypeassert // the map of the test
	tok, err := parseTiny(t, f)
	require.NoError(t, err)
	assert.Equal(t, []int64{0, 11, 2}, tok.encode("ﬁne", 8))
}

func TestTokenizerReadsTheStartOfAVeryLongWord(t *testing.T) {
	tok, err := parseTiny(t, tinyTokenizer(t))
	require.NoError(t, err)
	assert.Equal(t, tok.encode(strings.Repeat("ab", 100), 16), tok.encode(strings.Repeat("ab", maxWordBytes), 16))
	assert.Equal(t, tok.encode("x"+strings.Repeat("é", 100), 16), tok.encode("x"+strings.Repeat("é", maxWordBytes), 16))
}

func TestCutKeepsWholeRunes(t *testing.T) {
	assert.Equal(t, "ab", cut("ab", 4))
	assert.Equal(t, "a", cut("aé", 2))
	assert.Equal(t, "aé", cut("aé", 3))
	assert.Empty(t, cut("é", 1))
}

func TestTokenizerTakesTheLastOfAPieceTwiceInTheVocabulary(t *testing.T) {
	f := tinyTokenizer(t)
	f["model"].(map[string]any)["vocab"] = append(append([][2]any(nil), tinyVocabulary...), [2]any{"▁hello", -0.5}) //nolint:forcetypeassert // the map of the test
	tok, err := parseTiny(t, f)
	require.NoError(t, err)
	assert.Equal(t, []int64{0, 19, 2}, tok.encode("hello", 8))
}

func TestTokenizerRefusesWhatItDoesNotFollowExactly(t *testing.T) {
	for name, change := range map[string]func(f map[string]any){
		"an added token matched once normalized": func(f map[string]any) {
			f["added_tokens"] = []map[string]any{{"id": 4, "content": "hello", "normalized": true}}
		},
		"an added token of a single word": func(f map[string]any) {
			f["added_tokens"] = []map[string]any{{"id": 4, "content": "hello", "single_word": true}}
		},
		"an empty added token": func(f map[string]any) { f["added_tokens"] = []map[string]any{{"id": 4, "content": ""}} },
		"no normalizer":        func(f map[string]any) { delete(f, "normalizer") },
		"no Precompiled":       func(f map[string]any) { f["normalizer"] = map[string]any{"type": "NFKC"} },
		"a sequence without Precompiled": func(f map[string]any) {
			f["normalizer"] = map[string]any{"type": "Sequence", "normalizers": []map[string]any{}}
		},
		"an unknown normalizer in the sequence": func(f map[string]any) {
			n := f["normalizer"].(map[string]any)                                                               //nolint:forcetypeassert // the map of the test
			n["normalizers"] = append(n["normalizers"].([]map[string]any), map[string]any{"type": "Lowercase"}) //nolint:forcetypeassert // the map of the test
		},
		"two Precompiled": func(f map[string]any) {
			n := f["normalizer"].(map[string]any)        //nolint:forcetypeassert // the map of the test
			steps := n["normalizers"].([]map[string]any) //nolint:forcetypeassert // the map of the test
			n["normalizers"] = append(steps, steps[0])
		},
		"a Replace of another pattern": func(f map[string]any) {
			n := f["normalizer"].(map[string]any)        //nolint:forcetypeassert // the map of the test
			steps := n["normalizers"].([]map[string]any) //nolint:forcetypeassert // the map of the test
			n["normalizers"] = []map[string]any{steps[0], {"type": "Replace", "pattern": map[string]any{"Regex": `\s+`}, "content": " "}}
		},
		"a charsmap that is not": func(f map[string]any) {
			f["normalizer"] = map[string]any{"type": "Precompiled", "precompiled_charsmap": []byte{1}}
		},
		"no pre-tokenizer":         func(f map[string]any) { delete(f, "pre_tokenizer") },
		"another pre-tokenizer":    func(f map[string]any) { f["pre_tokenizer"] = map[string]any{"type": "Whitespace"} },
		"a replacement of two":     func(f map[string]any) { f["pre_tokenizer"] = map[string]any{"type": "Metaspace", "replacement": "__"} },
		"another model":            func(f map[string]any) { f["model"] = map[string]any{"type": "BPE", "vocab": map[string]int{}} },
		"no unknown token":         func(f map[string]any) { delete(f["model"].(map[string]any), "unk_id") },       //nolint:forcetypeassert // the map of the test
		"an unknown token outside": func(f map[string]any) { f["model"].(map[string]any)["unk_id"] = 99 },          //nolint:forcetypeassert // the map of the test
		"a byte fallback":          func(f map[string]any) { f["model"].(map[string]any)["byte_fallback"] = true }, //nolint:forcetypeassert // the map of the test
		"a vocabulary of pairs that are not": func(f map[string]any) {
			f["model"].(map[string]any)["vocab"] = [][]any{{"▁", "high"}} //nolint:forcetypeassert // the map of the test
		},
		"a vocabulary of pieces that are not": func(f map[string]any) {
			f["model"].(map[string]any)["vocab"] = [][]any{{1, 1.0}} //nolint:forcetypeassert // the map of the test
		},
		"a vocabulary of what is not pairs": func(f map[string]any) {
			f["model"].(map[string]any)["vocab"] = []any{"▁"} //nolint:forcetypeassert // the map of the test
		},
		"no post-processor":      func(f map[string]any) { delete(f, "post_processor") },
		"another post-processor": func(f map[string]any) { f["post_processor"] = map[string]any{"type": "BertProcessing"} },
		"a template without sequence": func(f map[string]any) {
			f["post_processor"].(map[string]any)["single"] = []map[string]any{{"SpecialToken": map[string]any{"id": "<s>"}}} //nolint:forcetypeassert // the map of the test
		},
		"a template of an unknown token": func(f map[string]any) {
			f["post_processor"].(map[string]any)["single"] = []map[string]any{{"SpecialToken": map[string]any{"id": "<cls>"}}, {"Sequence": map[string]any{"id": "A"}}} //nolint:forcetypeassert // the map of the test
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := tinyTokenizer(t)
			change(f)
			_, err := parseTiny(t, f)
			require.Error(t, err)
		})
	}
}

func TestLoadTokenizerFailsWithoutAFile(t *testing.T) {
	_, err := loadTokenizer(filepath.Join(t.TempDir(), "tokenizer.json"))
	require.Error(t, err)
	path := filepath.Join(t.TempDir(), "tokenizer.json")
	require.NoError(t, os.WriteFile(path, []byte("{"), 0o600))
	_, err = loadTokenizer(path)
	require.ErrorContains(t, err, path)
}
