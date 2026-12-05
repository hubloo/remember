package recall

import "encoding/json"

// The prompts and the schemas of the models, which the tests compare with docs/memory.md and with
// what the models get.
const (
	Rewriter = rewriter
	Selector = selector
)

// RewriterSchema and SelectorSchema are the schemas of the answers of the models.
var RewriterSchema, SelectorSchema json.RawMessage = rewriterSchema, selectorSchema
