package patterns

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/hubloo/remember/internal/capture"
)

const (
	// frenchBlank is a blank of French prose, which puts a no-break space, or a narrow one, before a
	// colon and inside guillemets.
	frenchBlank = `[ \t\x{00A0}\x{202F}]`
	// frenchWhich is a word after a name that says which secret it is, or a word in parentheses.
	frenchWhich = frenchBlank + `+(?:[\p{L}\p{N}_.-]+|\([\p{L}\p{N}_.-]+\))`
	// frenchBold is the mark of Markdown that may close or open a label in bold (**Mot de passe :**).
	frenchBold = `(?:\*\*|__)?`
	// frenchBare is a character of a value French prose gives bare: no blank, quote or guillemet,
	// nor the escape of a quote or of a line break of a JSON string.
	frenchBare = `(?:[^\s"'` + "`" + `«»\\\x{00A0}\x{202F}]|\\[^\s"'` + "`" + `nrt])`
)

// frenchPattern finds a name of a secret French prose gives a value: mot de passe, mdp, clé
// (secrète, privée, maître, client, d'API, d'accès, de chiffrement, de signature, de licence,
// d'authentification), jeton (d'accès, d'API), secret, identifiants (de connexion), and token,
// password and API key, which French borrows from English. The name starts the text, a line, the
// escape of a line break or of a tab of a JSON string, or follows what is no letter. French puts
// after the name what English puts before it: a word that says which (le mot de passe admin, le
// token généré, le token (prod)), then up to two phrases of what it is for (de staging, du serveur
// de prod). Then
// come est, était, sera, vaut, c'est or sont, a colon or an equals sign, or blanks alone right
// after the name or the word that says which (mdp x, Secret JWT x), and the value: bare, quoted, in guillemets, or a user and a password a
// slash parts. A guillemet or a quote left open is read no further than the next one, so that a
// line full of them is read once.
var frenchPattern = regexp.MustCompile(`(?i)(?:^|\\[nrt]|[^\p{L}\p{N}_])(?P<name>` +
	`mots?[ -]de[ -]passe|mdps?|passwords?|tokens?|api[ -]?keys?|secrets?|` +
	`(?P<key>cl(?:é|e|ef)s?)(?P<strong>` + frenchBlank + `+(?:secr[èe]tes?|priv[ée]es?|api|ma[iî]tres?|clients?|` +
	`d['’]` + frenchBlank + `*(?:api|acc[èe]s|authentification)|` +
	`de` + frenchBlank + `+(?:l['’]` + frenchBlank + `*api|chiffrement|signature|licence)))?|` +
	`jetons?(?:` + frenchBlank + `+(?:d['’]` + frenchBlank + `*(?:api|acc[èe]s)|api))?|` +
	`identifiants?(?P<login>` + frenchBlank + `+de` + frenchBlank + `+connexion)?)` +
	`(?:(?P<which>` + frenchWhich + `)?` +
	`(?P<of>(?:` + frenchBlank + `+(?:(?:de|du|des|pour|sur)(?:` + frenchBlank + `+(?:la|le|les))?` + frenchBlank +
	`+|d['’]|de` + frenchBlank + `+l['’])[\p{L}\p{N}_.-]+){0,2})` + frenchBold +
	`(?P<gap>` + frenchBlank + `*,?` + frenchBlank + `*)` +
	`(?:(?P<sign>[:=])|(?:est|[ée]tait|sera|vaut|c['’]est|sont)(?:` + frenchBlank + `*:)?` + frenchBlank + `)|` +
	`(?P<blankWhich>` + frenchWhich + `)?(?P<blank>` + frenchBlank + `))` + frenchBold + frenchBlank + `*(?P<at>)` +
	`(?:«` + frenchBlank + `*(?P<guillemets>[^«»\n]*?)` + frenchBlank + `*»|` +
	`\\"(?P<escaped>(?:[^"\\\n]|\\[^"\n])*)\\"|"(?P<double>[^"\n]*)"|'(?P<single>[^'\n]*)'|` +
	`(?P<value>` + frenchBare + `+(?:` + frenchBlank + `*/` + frenchBlank + `*` + frenchBare + `+)?))`)

var (
	frenchNameGroup       = frenchPattern.SubexpIndex("name")
	frenchKeyGroup        = frenchPattern.SubexpIndex("key")
	frenchStrongGroup     = frenchPattern.SubexpIndex("strong")
	frenchLoginGroup      = frenchPattern.SubexpIndex("login")
	frenchWhichGroups     = []int{frenchPattern.SubexpIndex("which"), frenchPattern.SubexpIndex("blankWhich")}
	frenchOfGroup         = frenchPattern.SubexpIndex("of")
	frenchGapGroup        = frenchPattern.SubexpIndex("gap")
	frenchSignGroup       = frenchPattern.SubexpIndex("sign")
	frenchBlankGroup      = frenchPattern.SubexpIndex("blank")
	frenchAtGroup         = frenchPattern.SubexpIndex("at")
	frenchGuillemetsGroup = frenchPattern.SubexpIndex("guillemets")
	frenchValueGroup      = frenchPattern.SubexpIndex("value")
	frenchQuoteGroups     = []int{
		frenchPattern.SubexpIndex("escaped"),
		frenchPattern.SubexpIndex("double"),
		frenchPattern.SubexpIndex("single"),
	}
)

// noBreakBlanks are the blanks French puts before a colon, which English never does.
const noBreakBlanks = "\u00a0\u202f"

var (
	// frenchNames are the words, one of which every line that names a secret in French holds.
	frenchNames = []string{"passe", "mdp", "clé", "cle", "jeton", "identifiant"}
	// englishNames are the words of the names of English French borrows, which frenchPattern reads
	// where French says them (frenchCue), or with a word after them that says which.
	englishNames = []string{"password", "token", "key", "secret"}
	// frenchCueWords are the words of French one of which a line that names a secret in English
	// holds where French says it: articles, links, the words of a phrase of what a secret is for.
	frenchCueWords = []string{"le", "la", "les", "de", "du", "des", "pour", "sur", "est", "etait", "sera", "vaut", "sont"}
	// frenchLeads are the first bytes of the characters of French English has not: the letters with
	// accents, the no-break spaces, the guillemets and the apostrophe of typography.
	frenchLeads = []byte{0xc2, 0xc3, 0xc5, 0xe2}
)

// frenchLine reports whether line may hold a secret frenchPattern reads: it holds a name of French,
// or a name of English and a word of French, a character English has not, or a word after the
// name that says which (Secret JWT : x). Most lines of code and of English that name a secret hold
// none of them, and the pattern costs them nothing. It looks for each with strings.IndexByte,
// which reads a long line many times faster than a loop over its bytes.
func frenchLine(line string) bool {
	if holdsAny(line, frenchNames) {
		return true
	}
	if !holdsAny(line, englishNames) {
		return false
	}
	for _, lead := range frenchLeads {
		if strings.IndexByte(line, lead) >= 0 {
			return true
		}
	}
	for _, w := range frenchCueWords {
		if eachFold(line, w, func(i int) bool { return wordStart(line, i) && wordEnd(line, i+len(w)) }) {
			return true
		}
	}
	for _, w := range englishNames {
		if eachFold(line, w, func(i int) bool { return qualifiedAt(line, i+len(w)) }) {
			return true
		}
	}
	return elision(line)
}

// eachFold reports whether at holds for one of the places where text holds word, in lower case
// ASCII, in any case. It looks for the first letter of word in each case apart, so that a text
// is read once for each.
func eachFold(text, word string, at func(i int) bool) bool {
	for _, first := range []byte{word[0], word[0] - 'a' + 'A'} {
		for from := 0; ; {
			i := strings.IndexByte(text[from:], first)
			if i < 0 {
				break
			}
			i += from
			if len(text)-i >= len(word) && strings.EqualFold(text[i:i+len(word)], word) && at(i) {
				return true
			}
			from = i + 1
		}
	}
	return false
}

// wordStart reports whether a word starts at i in text: no letter comes right before it, but the
// n, r or t of the escape of a line break or of a tab of a JSON string (x\nle token).
func wordStart(text string, i int) bool {
	return i == 0 || !isLetter(text[i-1]) || i >= 2 && text[i-2] == '\\' && strings.IndexByte("nrt", text[i-1]) >= 0
}

// wordEnd reports whether a word ends at i in text: no letter comes right after it.
func wordEnd(text string, i int) bool {
	return i == len(text) || !isLetter(text[i])
}

// qualifiedAt reports whether the name that ends at i in text, or a longer word it starts, is
// followed by blanks and a word that says which, a word in parentheses included (Token (prod)),
// but not a number in parentheses (--- PASS: TestToken (0.01s)).
func qualifiedAt(text string, i int) bool {
	for i < len(text) && isLetter(text[i]) {
		i++
	}
	blanks := i
	for i < len(text) && (text[i] == ' ' || text[i] == '\t') {
		i++
	}
	if i < len(text)-1 && text[i] == '(' {
		i++
	}
	return i > blanks && i < len(text) && (isLetter(text[i]) || isDigit(text[i]) && text[i-1] != '(')
}

// elision reports whether text holds an article or a preposition elided before an apostrophe:
// l'API key, d'accès, c'est.
func elision(text string) bool {
	for from := 0; ; {
		i := strings.IndexByte(text[from:], '\'')
		if i < 0 {
			return false
		}
		i += from
		if i > 0 && strings.IndexByte("lLdDcC", text[i-1]) >= 0 && wordStart(text, i-1) {
			return true
		}
		from = i + 1
	}
}

// callStart is a value that starts a call: hacher(mdp, sel), jwt.sign(payload, cle).
var callStart = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$.]*\(`)

// labelPrefix is what may come before a label that starts its line: blanks, the escape of a tab,
// the mark of an item of a list, its number, the marks of a heading, of a quote or of bold.
var labelPrefix = regexp.MustCompile(`^(?:[ \t]|\\t|[-*•+>#_]|[0-9]+[.)])*$`)

// redactFrenchProse redacts the value French prose gives a name of a secret, as the English of
// redactBlankAssignments: the value of a name that says a secret of its own is one when it holds a
// digit or a symbol and is no code; the value of a key of no other kind (la clé) when it looks
// generated. A bare value of words alone, accents and apostrophes included, is none (le mot de
// passe est réinitialisé), but where it is the value itself: in quotes, in guillemets, or after a
// label that starts its line or a string (Mot de passe : soleil), whose value runs to the end of
// the line or of the string. It searches again past a candidate it leaves, and from the end of a
// secret it redacts, which may end before the candidate: mdp root : x / mdp user : y.
func redactFrenchProse(text string) string {
	var b strings.Builder
	last := 0
	for pos := 0; pos < len(text); {
		m := frenchPattern.FindStringSubmatchIndex(text[pos:])
		if m == nil {
			break
		}
		for i := range m {
			if m[i] >= 0 {
				m[i] += pos
			}
		}
		start, stops, family, ok := frenchAssigned(text, m)
		if !ok {
			pos = m[1]
			continue
		}
		b.WriteString(text[last:start])
		b.WriteString(capture.Marker(family))
		last, pos = stops, stops
	}
	if last == 0 {
		return text
	}
	b.WriteString(text[last:])
	return b.String()
}

// frenchCandidate is what the groups of a candidate of frenchPattern say of it: its name, the word
// after it that says which, whether a phrase says what it is for, the blanks before its link,
// whether that link is a sign or blanks alone, and whether guillemets hold its value.
type frenchCandidate struct {
	name, which            string
	of                     bool
	gap                    string
	sign, blank, guillemet bool
}

func frenchCandidateOf(text string, m []int) frenchCandidate {
	group := func(g int) string {
		if m[2*g] < 0 {
			return ""
		}
		return text[m[2*g]:m[2*g+1]]
	}
	return frenchCandidate{
		name:      strings.ToLower(group(frenchNameGroup)),
		which:     strings.ToLower(strings.TrimLeft(group(frenchWhichGroups[0])+group(frenchWhichGroups[1]), " \t"+noBreakBlanks)),
		of:        group(frenchOfGroup) != "",
		gap:       group(frenchGapGroup),
		sign:      m[2*frenchSignGroup] >= 0,
		blank:     m[2*frenchBlankGroup] >= 0,
		guillemet: m[2*frenchGuillemetsGroup] >= 0,
	}
}

// frenchAssigned returns where the value of the candidate m starts in text, where its secret
// ends, and its family, or false when it holds none.
func frenchAssigned(text string, m []int) (start, stops int, family string, ok bool) {
	c := frenchCandidateOf(text, m)
	nameStart := m[2*frenchNameGroup]
	family, strong, english := frenchFamily(c.name, m)
	// A name of English French does not say is read only with a word that says which (Secret JWT :
	// x): alone, it is left to the rules of English.
	english = english && !c.frenchCue(text, nameStart)
	// A word that says something about the secret rather than which it is (token count : 42). A
	// sign right after the word is no link of prose, but code (curl -u $USER:$PASSWORD https://x).
	if family == "" || aboutSecret[c.which] || insideMarker(text, nameStart) ||
		english && (c.which == "" || c.sign && !strings.ContainsAny(c.gap, " \t")) {
		return 0, 0, "", false
	}
	start, end, quoted := frenchValue(m)
	value := text[start:end]
	// A value in quotes holds no blank at its ends: those are the quotes of two strings of code
	// (print("mdp: " + mdp + ")")).
	if quoted && !c.guillemet && strings.TrimSpace(value) != value {
		return 0, 0, "", false
	}
	closer, label := "", false
	if c.sign && c.which == "" && !c.of {
		closer, label = frenchLabel(text, nameStart)
	}
	stops = end
	if !quoted {
		switch {
		case label:
			// The value of a label runs to the end of its line, or of the string it opens or sits in.
			start = m[2*frenchAtGroup]
			end = valueEnd(text, start, closer)
			value, stops = text[start:end], end
		default:
			// A user and a password a slash parts are the value of credentials alone.
			if i := strings.IndexAny(value, " \t"+noBreakBlanks); i >= 0 && family != "credentials" {
				end = start + i
			}
			value, stops = proseValue(text, start, end)
		}
		if codeStart(text[start:end]) {
			return 0, 0, "", false
		}
	}
	if value == "" || !holdsSecret(value, c.name) || plainWords[strings.ToLower(value)] {
		return 0, 0, "", false
	}
	if (!quoted && !label || c.blank) && onlyWords(value) {
		return 0, 0, "", false
	}
	// A number is what a table of English says of a secret (Password Attempts : 3).
	if english && bareNumber.MatchString(value) {
		return 0, 0, "", false
	}
	if !strong {
		return start, stops, family, opaque(value)
	}
	// The value of a label or in quotes is the value itself, whatever symbol starts it (Mot de passe
	// : @dmin2024), but for a reference, code, or a list in brackets (MDP = (S, A, P, R)).
	if label || quoted {
		return start, stops, family, !reference(value) && !codeValue(value) && strings.IndexByte("([{<", value[0]) < 0
	}
	// A path to an element is code, whatever digit it holds (mdp = args[1]).
	return start, stops, family, proseSecret(value) && !expression.MatchString(value)
}

// bareNumber is a number alone: 3, 1500, 1,500, 99.9.
var bareNumber = regexp.MustCompile(`^[0-9]+(?:[.,][0-9]+)*$`)

// frenchCue reports whether a candidate of a name of English is French, which the rules of English
// never read: an article before the name (le token, l'API key), a link of French, a phrase of what
// it is for, a word after the name with a letter English has not (le token généré), a no-break
// space before its sign, or guillemets. A name of English and a sign alone are English, its rules
// read them (Password Strength : 3, the secret sauce: 2 cups).
func (c frenchCandidate) frenchCue(text string, pos int) bool {
	return !c.sign && !c.blank || c.of || c.guillemet || frenchArticle(text, pos) ||
		strings.ContainsFunc(c.which, func(r rune) bool { return r > unicode.MaxASCII }) ||
		strings.ContainsAny(c.gap, noBreakBlanks)
}

// frenchArticle reports whether an article of French comes before pos: le, la, les, or l', the
// escape of a line break of a JSON string before it included (x\nle token).
func frenchArticle(text string, pos int) bool {
	before := text[:pos]
	for _, apostrophe := range []string{"'", "’"} {
		if rest, ok := strings.CutSuffix(before, apostrophe); ok {
			return (strings.HasSuffix(rest, "l") || strings.HasSuffix(rest, "L")) && wordStart(rest, len(rest)-1)
		}
	}
	before = strings.TrimRight(before, " \t")
	for _, article := range []string{"le", "la", "les"} {
		if i := len(before) - len(article); i >= 0 && strings.EqualFold(before[i:], article) && wordStart(before, i) {
			return true
		}
	}
	return false
}

// frenchFamily returns the family of the secret a name of frenchPattern says, whether its every
// value with a digit or a symbol is one, and whether it is a word of English, or no family for
// an identifiant, which names a user.
func frenchFamily(name string, m []int) (family string, strong, english bool) {
	switch {
	case m[2*frenchKeyGroup] >= 0:
		return "key", m[2*frenchStrongGroup] >= 0, false
	case strings.HasPrefix(name, "jeton"):
		return "token", true, false
	case strings.HasPrefix(name, "token"):
		return "token", true, true
	case strings.HasPrefix(name, "secret"):
		return "secret", true, true
	case strings.HasPrefix(name, "password"):
		return "password", true, true
	case strings.HasPrefix(name, "api"):
		return "key", true, true
	case strings.HasPrefix(name, "identifiant"):
		if m[2*frenchLoginGroup] < 0 && !strings.HasSuffix(name, "s") {
			return "", false, false
		}
		return "credentials", true, false
	}
	return "password", true, false
}

// frenchValue returns where the value of the candidate m is, inside its guillemets or its quotes,
// and whether they hold it.
func frenchValue(m []int) (start, end int, quoted bool) {
	for _, g := range append([]int{frenchGuillemetsGroup}, frenchQuoteGroups...) {
		if m[2*g] >= 0 {
			return m[2*g], m[2*g+1], true
		}
	}
	return m[2*frenchValueGroup], m[2*frenchValueGroup+1], false
}

// frenchLabel reports whether the name at pos is a label: it opens a string (print("mdp: " + x),
// {"msg":"Mot de passe : x"}), or starts its line, but for the marks of a list, of a heading or of
// bold; and returns what closes the string the label opens or sits in.
func frenchLabel(text string, pos int) (closer string, ok bool) {
	start, inString := lineOf(text, pos)
	before := text[start:pos]
	switch {
	case strings.HasSuffix(before, `\"`):
		return `\"`, true
	case before != "" && strings.IndexByte("\"'`", before[len(before)-1]) >= 0 && !elided(before):
		return before[len(before)-1:], true
	case lineCut(text, start) || !labelPrefix.MatchString(before):
		return "", false
	case inString:
		return `"`, true
	}
	return "", true
}

// codeStart reports whether a value starts with code: a call its first blank cuts open (hacher(mdp,
// sel)), or an element a quote names (request.form["mdp"]). A call closed is read by proseSecret,
// so that a password that holds a parenthesis is one (Xy7(abc)!).
func codeStart(value string) bool {
	if i := strings.IndexAny(value, " \t"+noBreakBlanks); i >= 0 {
		value = value[:i]
	}
	return callStart.MatchString(value) && strings.Count(value, "(") > strings.Count(value, ")") ||
		strings.HasSuffix(value, "[")
}

// onlyWords reports whether value holds words alone, and the blanks, the apostrophes and the
// hyphens between them: words of letters of English, or lower-case words with accents
// (réinitialisé), as the rules of English read them. A word of capitals with accents, or of
// letters of another script, may be a password (Пароль).
func onlyWords(value string) bool {
	for _, w := range strings.FieldsFunc(value, func(c rune) bool { return strings.ContainsRune(" \t'’-"+noBreakBlanks, c) }) {
		if !onlyLetters(w) && !accentedWord(w) {
			return false
		}
	}
	return true
}

// elided reports whether text ends with an apostrophe a letter comes right before: an elided
// article (l'API key), not a quote.
func elided(text string) bool {
	return len(text) > 1 && text[len(text)-1] == '\'' && isLetter(text[len(text)-2])
}
