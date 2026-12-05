package onnx

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

// tokenizer turns a text into the token ids of bge-m3 as the AutoTokenizer of Hugging Face
// transformers does: the XLM-RoBERTa tokenizer, built from the vocabulary, the Precompiled
// normalizer and the special tokens of tokenizer.json. Its special tokens are taken out of the raw
// text; the rest is normalized by the charsmap, split on whitespace into words, each starting
// with the Metaspace replacement and cut into the pieces of the best score (Unigram); the whole
// is framed by the template of the post-processor. The whitespace split is what transformers
// adds to the pipeline tokenizer.json describes, which would keep a trailing space as a token of
// its own; it is also what SentencePiece, which bge-m3 was trained with, does. It refuses a
// tokenizer.json of another kind rather than tokenize it differently.
type tokenizer struct {
	added    []addedToken
	charsmap *charsmap
	// replacement starts each word: ▁.
	replacement string
	unigram     *unigram
	// prefix and suffix frame the ids of every text: <s> and </s>.
	prefix, suffix []int64
}

// addedToken is a special token, taken out of the raw text before anything else.
type addedToken struct {
	id      int64
	content string
	// lstrip and rstrip take the whitespace before or after it along with it.
	lstrip, rstrip bool
}

// The parts of tokenizer.json the tokenizer reads.
type (
	tokenizerFile struct {
		AddedTokens   []addedTokenFile   `json:"added_tokens"`
		Normalizer    *normalizerFile    `json:"normalizer"`
		PreTokenizer  *preTokenizerFile  `json:"pre_tokenizer"`
		PostProcessor *postProcessorFile `json:"post_processor"`
		Model         modelFile          `json:"model"`
	}
	addedTokenFile struct {
		ID         int64  `json:"id"`
		Content    string `json:"content"`
		SingleWord bool   `json:"single_word"`
		LStrip     bool   `json:"lstrip"`
		RStrip     bool   `json:"rstrip"`
		Normalized bool   `json:"normalized"`
	}
	normalizerFile struct {
		Type                string           `json:"type"`
		Normalizers         []normalizerFile `json:"normalizers"`
		PrecompiledCharsmap []byte           `json:"precompiled_charsmap"`
		Pattern             struct {
			Regex *string `json:"Regex"`
		} `json:"pattern"`
		Content *string `json:"content"`
	}
	preTokenizerFile struct {
		Type        string `json:"type"`
		Replacement string `json:"replacement"`
	}
	postProcessorFile struct {
		Type   string `json:"type"`
		Single []struct {
			SpecialToken *struct {
				ID string `json:"id"`
			} `json:"SpecialToken"`
			Sequence *struct {
				ID string `json:"id"`
			} `json:"Sequence"`
		} `json:"single"`
		SpecialTokens map[string]struct {
			IDs []int64 `json:"ids"`
		} `json:"special_tokens"`
	}
	modelFile struct {
		Type         string      `json:"type"`
		UnkID        *int        `json:"unk_id"`
		Vocab        []vocabItem `json:"vocab"`
		ByteFallback bool        `json:"byte_fallback"`
	}
)

// vocabItem is a piece of the vocabulary and its score, [piece, score] in tokenizer.json.
type vocabItem struct {
	piece string
	score float64
}

func (v *vocabItem) UnmarshalJSON(b []byte) error {
	var pair [2]json.RawMessage
	if err := json.Unmarshal(b, &pair); err != nil {
		return err //nolint:wrapcheck // parseTokenizer says which file
	}
	if err := json.Unmarshal(pair[0], &v.piece); err != nil {
		return err //nolint:wrapcheck // parseTokenizer says which file
	}
	return json.Unmarshal(pair[1], &v.score) //nolint:wrapcheck // parseTokenizer says which file
}

// errUnsupported is returned for a tokenizer.json the tokenizer does not know to follow exactly.
var errUnsupported = errors.New("unsupported tokenizer")

// loadTokenizer reads the tokenizer of the tokenizer.json at path.
func loadTokenizer(path string) (*tokenizer, error) {
	b, err := os.ReadFile(path) //nolint:gosec // a file of the downloads folder
	if err != nil {
		return nil, fmt.Errorf("read the tokenizer: %w", err)
	}
	t, err := parseTokenizer(b)
	if err != nil {
		return nil, fmt.Errorf("read the tokenizer %s: %w", path, err)
	}
	return t, nil
}

// parseTokenizer reads the tokenizer of the content of a tokenizer.json.
func parseTokenizer(b []byte) (*tokenizer, error) {
	var f tokenizerFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err //nolint:wrapcheck // loadTokenizer says which file
	}
	t := &tokenizer{}
	for _, a := range f.AddedTokens {
		if a.Normalized || a.SingleWord || a.Content == "" {
			return nil, fmt.Errorf("%w: the added token %q", errUnsupported, a.Content)
		}
		t.added = append(t.added, addedToken{id: a.ID, content: a.Content, lstrip: a.LStrip, rstrip: a.RStrip})
	}
	charsmap, err := readNormalizer(f.Normalizer)
	if err != nil {
		return nil, err
	}
	if t.charsmap, err = parseCharsmap(charsmap); err != nil {
		return nil, err
	}
	if p := f.PreTokenizer; p == nil || p.Type != "Metaspace" || utf8.RuneCountInString(p.Replacement) != 1 {
		return nil, fmt.Errorf("%w: a pre-tokenizer other than Metaspace on one character", errUnsupported)
	}
	t.replacement = f.PreTokenizer.Replacement
	if t.unigram, err = parseUnigram(f.Model); err != nil {
		return nil, err
	}
	if t.prefix, t.suffix, err = parseTemplate(f.PostProcessor); err != nil {
		return nil, err
	}
	return t, nil
}

// readNormalizer returns the charsmap of n: one Precompiled normalizer, alone or in a Sequence
// with Replace steps of runs of spaces by one, which the split on whitespace makes of no effect.
// Any other step is refused rather than left out.
func readNormalizer(n *normalizerFile) ([]byte, error) {
	if n == nil {
		return nil, fmt.Errorf("%w: no normalizer", errUnsupported)
	}
	steps := []normalizerFile{*n}
	if n.Type == "Sequence" {
		steps = n.Normalizers
	}
	var charsmap []byte
	precompiled := false
	for _, step := range steps {
		switch {
		case step.Type == "Precompiled" && !precompiled:
			charsmap, precompiled = step.PrecompiledCharsmap, true
		case step.Type == "Replace" && step.Pattern.Regex != nil && *step.Pattern.Regex == " {2,}" &&
			step.Content != nil && *step.Content == " ":
		default:
			return nil, fmt.Errorf("%w: the normalizer %s", errUnsupported, step.Type)
		}
	}
	if !precompiled {
		return nil, fmt.Errorf("%w: no Precompiled normalizer", errUnsupported)
	}
	return charsmap, nil
}

// words splits a normalized text on whitespace into its words, each starting with the
// replacement, and cut again before each replacement inside it.
func (t *tokenizer) words(s string) []string {
	var words []string
	for _, field := range strings.FieldsFunc(s, unicode.IsSpace) {
		if !strings.HasPrefix(field, t.replacement) {
			field = t.replacement + field
		}
		for field != "" {
			next := strings.Index(field[len(t.replacement):], t.replacement)
			if next < 0 {
				words = append(words, field)
				break
			}
			words = append(words, field[:len(t.replacement)+next])
			field = field[len(t.replacement)+next:]
		}
	}
	return words
}

func parseTemplate(p *postProcessorFile) (prefix, suffix []int64, err error) {
	if p == nil || p.Type != "TemplateProcessing" {
		return nil, nil, fmt.Errorf("%w: a post-processor other than TemplateProcessing", errUnsupported)
	}
	sequences := 0
	for _, part := range p.Single {
		switch {
		case part.Sequence != nil:
			sequences++
		case part.SpecialToken != nil:
			special, ok := p.SpecialTokens[part.SpecialToken.ID]
			if !ok {
				return nil, nil, fmt.Errorf("%w: the template names an unknown token %q", errUnsupported, part.SpecialToken.ID)
			}
			if sequences == 0 {
				prefix = append(prefix, special.IDs...)
			} else {
				suffix = append(suffix, special.IDs...)
			}
		}
	}
	if sequences != 1 {
		return nil, nil, fmt.Errorf("%w: a template without exactly one sequence", errUnsupported)
	}
	return prefix, suffix, nil
}

// encode returns the ids of text, framed by the template and cut to maxTokens ids at most: the
// first ones of the text, then the end of the template.
func (t *tokenizer) encode(text string, maxTokens int) []int64 {
	limit := max(maxTokens-len(t.suffix), len(t.prefix))
	ids := append(make([]int64, 0, min(maxTokens, len(text)+len(t.prefix)+len(t.suffix))), t.prefix...)
	for _, part := range t.split(text) {
		if len(ids) >= limit {
			break
		}
		if part.special {
			ids = append(ids, part.id)
			continue
		}
		for _, word := range t.words(t.charsmap.normalize(part.text)) {
			if len(ids) >= limit {
				break
			}
			ids = t.unigram.encode(cut(word, maxWordBytes), ids)
		}
	}
	if len(ids) > limit {
		ids = ids[:limit]
	}
	return append(ids, t.suffix...)
}

// maxWordBytes bounds the bytes of a word the Unigram model reads, whose work and memory grow
// with them: a text without a space (minified code, a blob of base64) would cost its whole length,
// when the tokens a text keeps come from its first few kilobytes.
const maxWordBytes = 64 << 10

// cut returns the start of word of n bytes at most, on a boundary of its runes.
func cut(word string, n int) string {
	if len(word) <= n {
		return word
	}
	for n > 0 && !utf8.RuneStart(word[n]) {
		n--
	}
	return word[:n]
}

// part is a piece of a text: a special token, or the text between two of them.
type part struct {
	text    string
	special bool
	id      int64
}

// split takes the special tokens out of text: at each place, the longest one that starts there,
// the leftmost first.
func (t *tokenizer) split(text string) []part {
	var parts []part
	start := 0
	for i := 0; i < len(text); {
		token, ok := t.addedAt(text[i:])
		if !ok {
			_, size := utf8.DecodeRuneInString(text[i:])
			i += size
			continue
		}
		from, to := i, i+len(token.content)
		if token.lstrip {
			from = start + len(strings.TrimRightFunc(text[start:from], unicode.IsSpace))
		}
		if token.rstrip {
			to = len(text) - len(strings.TrimLeftFunc(text[to:], unicode.IsSpace))
		}
		if start < from {
			parts = append(parts, part{text: text[start:from]})
		}
		parts = append(parts, part{special: true, id: token.id})
		start, i = to, to
	}
	if start < len(text) {
		parts = append(parts, part{text: text[start:]})
	}
	return parts
}

// addedAt returns the longest special token s starts with.
func (t *tokenizer) addedAt(s string) (addedToken, bool) {
	var found addedToken
	ok := false
	for _, a := range t.added {
		if strings.HasPrefix(s, a.content) && len(a.content) > len(found.content) {
			found, ok = a, true
		}
	}
	return found, ok
}

// unigram is a Unigram model: the pieces of a word are those of the best total score, found by
// the Viterbi algorithm over the pieces of the vocabulary.
type unigram struct {
	ids    map[string]int64
	scores []float64
	// longest is the length in bytes of the longest piece.
	longest int
	unkID   int64
	// unkScore is the score of a character no piece covers: the lowest score of the vocabulary
	// less 10, as SentencePiece gives it.
	unkScore float64
}

func parseUnigram(m modelFile) (*unigram, error) {
	if m.Type != "Unigram" || m.UnkID == nil || m.ByteFallback || len(m.Vocab) == 0 {
		return nil, fmt.Errorf("%w: a model other than Unigram with an unknown token and no byte fallback", errUnsupported)
	}
	if *m.UnkID < 0 || *m.UnkID >= len(m.Vocab) {
		return nil, fmt.Errorf("%w: the unknown token %d is out of the vocabulary", errUnsupported, *m.UnkID)
	}
	u := &unigram{ids: make(map[string]int64, len(m.Vocab)), scores: make([]float64, len(m.Vocab)), unkID: int64(*m.UnkID)}
	lowest := m.Vocab[0].score
	for i, v := range m.Vocab {
		// A piece twice in the vocabulary is the last one, as for Hugging Face.
		u.ids[v.piece] = int64(i)
		u.scores[i] = v.score
		u.longest = max(u.longest, len(v.piece))
		lowest = min(lowest, v.score)
	}
	u.unkScore = lowest - 10
	return u, nil
}

// node is the end of the best path found to a place of a word.
type node struct {
	score float64
	start int
	id    int64
	set   bool
}

// encode appends the ids of the pieces of word to ids: consecutive characters no piece covers
// make one unknown token.
func (u *unigram) encode(word string, ids []int64) []int64 {
	best := make([]node, len(word)+1)
	for start := 0; start < len(word); {
		_, size := utf8.DecodeRuneInString(word[start:])
		base := best[start].score
		single := false
		for end := start + 1; end <= min(len(word), start+u.longest); end++ {
			id, ok := u.ids[word[start:end]]
			if !ok {
				continue
			}
			if score := base + u.scores[id]; !best[end].set || score > best[end].score {
				best[end] = node{score: score, start: start, id: id, set: true}
			}
			single = single || end-start == size
		}
		if !single {
			if score := base + u.unkScore; !best[start+size].set || score > best[start+size].score {
				best[start+size] = node{score: score, start: start, id: u.unkID, set: true}
			}
		}
		start += size
	}
	// The path read from its end; the unknown characters next to each other fused into one.
	var pieces []string
	unknownFrom := -1
	for end := len(word); end > 0; {
		n := best[end]
		if n.id == u.unkID {
			if unknownFrom < 0 {
				unknownFrom = end
			}
		} else {
			if unknownFrom >= 0 {
				pieces = append(pieces, word[end:unknownFrom])
				unknownFrom = -1
			}
			pieces = append(pieces, word[n.start:end])
		}
		end = n.start
	}
	if unknownFrom >= 0 {
		pieces = append(pieces, word[:unknownFrom])
	}
	for i := len(pieces) - 1; i >= 0; i-- {
		id, ok := u.ids[pieces[i]]
		if !ok {
			id = u.unkID
		}
		ids = append(ids, id)
	}
	return ids
}
