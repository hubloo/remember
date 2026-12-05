package recall_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/recall"
)

// documented returns the text block of docs/memory.md under the heading, which holds the prompt
// the benchmark measured.
func documented(t *testing.T, heading string) string {
	t.Helper()
	doc, err := os.ReadFile("../../docs/memory.md")
	require.NoError(t, err)
	_, section, found := strings.Cut(string(doc), "\n"+heading+"\n")
	require.True(t, found, heading)
	_, block, found := strings.Cut(section, "```text\n")
	require.True(t, found, "the block of %s", heading)
	prompt, _, found := strings.Cut(block, "\n```")
	require.True(t, found, "the end of the block of %s", heading)
	return prompt
}

func TestThePromptsAreTheOnesMeasured(t *testing.T) {
	assert.Equal(t, recall.Rewriter, documented(t, "### The rewriter (fast), measured"))
	assert.Equal(t, recall.Selector, documented(t, "### The selector (strong), measured"))
}

func TestTheSchemasBoundTheAnswers(t *testing.T) {
	var rewriter struct {
		Properties struct {
			Queries struct {
				MaxItems int `json:"maxItems"`
			} `json:"queries"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	require.NoError(t, json.Unmarshal(recall.RewriterSchema, &rewriter))
	assert.Equal(t, recall.Queries, rewriter.Properties.Queries.MaxItems)
	assert.Equal(t, []string{"queries"}, rewriter.Required)

	var selector struct {
		Properties struct {
			Picks struct {
				MaxItems int `json:"maxItems"`
				Items    struct {
					Required []string `json:"required"`
				} `json:"items"`
			} `json:"picks"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	require.NoError(t, json.Unmarshal(recall.SelectorSchema, &selector))
	assert.Equal(t, recall.Picks, selector.Properties.Picks.MaxItems)
	assert.Equal(t, []string{"id", "takeaway"}, selector.Properties.Picks.Items.Required)
	assert.Equal(t, []string{"picks"}, selector.Required)
}
