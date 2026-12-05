package onnx

import (
	"bufio"
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTokenizerMatchesHuggingFace compares the ids of the pinned tokenizer of bge-m3 with those
// the AutoTokenizer of transformers 5.26 gives made-up texts of every kind, truncated to 256
// tokens, kept in testdata/tokenizer.jsonl, which testdata/tokenizer.py writes.
func TestTokenizerMatchesHuggingFace(t *testing.T) {
	bge := models["bge-m3"]
	tok, err := loadTokenizer(cached(t, bge.tokenizer))
	require.NoError(t, err)
	f, err := os.Open("testdata/tokenizer.jsonl")
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	lines := bufio.NewScanner(f)
	lines.Buffer(nil, 1<<20)
	count := 0
	for lines.Scan() {
		var want struct {
			Text string  `json:"text"`
			IDs  []int64 `json:"ids"`
		}
		require.NoError(t, json.Unmarshal(lines.Bytes(), &want))
		assert.Equal(t, want.IDs, tok.encode(want.Text, bge.maxTokens), "%q", want.Text)
		count++
	}
	require.NoError(t, lines.Err())
	assert.GreaterOrEqual(t, count, 300)
}
