package session

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/journal"
	"github.com/hubloo/remember/internal/knowledge"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
)

var (
	goProject = project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}
	notes     = project.Project{Key: "folder:notes", Name: "notes"}
)

func TestAnEndingKeepsTheIDsItWasGivenOnceEach(t *testing.T) {
	entries := []journal.Entry{{ID: 101}, {ID: 102}}
	threads := []Thread{{ID: 201}, {ID: 202}}

	e, err := readEnding(`{"summary": " Moved. ", "threads_closed": ["202", "#201", "202", "x", "999", " 201 "],
		"facts": [{"statement": "S.", "level": "project", "nature": "rule", "origin": "inferred",
		"sources": ["102", "#101", "102", "103", ""]}]}`, goProject, entries, threads)

	require.NoError(t, err)
	assert.Equal(t, "Moved.", e.summary)
	assert.Equal(t, []int64{202, 201}, e.closed)
	require.Len(t, e.facts, 1)
	assert.Equal(t, []int64{102, 101}, e.facts[0].Sources)
}

func TestAnEndingNamesAThreadLeftWithoutSubjectByItsFirstSentence(t *testing.T) {
	e, err := readEnding(`{"summary": "Moved.", "threads_left": [
		{"subject": " ", "text": "Run the benchmarks. They are slow."},
		{"subject": "", "text": " "},
		{"subject": " Lexer ", "text": " Split the lexer. "}]}`, goProject, nil, nil)

	require.NoError(t, err)
	assert.Equal(t, []Thread{
		{Subject: "Run the benchmarks.", Text: "Run the benchmarks. They are slow."},
		{Subject: "Lexer", Text: "Split the lexer."},
	}, e.left)
}

func TestAnEndingPlacesItsFactsInTheProjectOfTheSession(t *testing.T) {
	e, err := readEnding(`{"summary": "Moved.", "facts": [
		{"statement": "An org fact.", "level": "organization", "nature": "rule", "origin": "observed", "why": " Why. "}]}`,
		notes, nil, nil)

	require.NoError(t, err)
	assert.Equal(t, []knowledge.Draft{{Statement: "An org fact.", Place: records.Place{
		Level: records.LevelProject,
		Key:   notes.Key,
	}, Project: notes, Nature: records.NatureRule, Origin: records.OriginObserved, Why: "Why."}}, e.facts)
}

func TestAnEndingKeepsWithinTheBoundsOfAnAnswer(t *testing.T) {
	long := strings.Repeat("é", 3000)
	var a endAnswer
	a.Summary = long
	for range maxThreadsLeft + 2 {
		a.ThreadsLeft = append(a.ThreadsLeft, answerThread{Subject: long, Text: long})
	}
	for range maxFacts + 2 {
		a.Facts = append(a.Facts, answerFact{
			Statement: long, Level: "project", Nature: "rule", Origin: "observed", Why: long,
		})
	}
	text, err := json.Marshal(a)
	require.NoError(t, err)

	e, err := readEnding(string(text), goProject, nil, nil)

	require.NoError(t, err)
	assert.Equal(t, maxSummaryRunes, utf8.RuneCountInString(e.summary))
	require.Len(t, e.left, maxThreadsLeft)
	assert.Equal(t, maxSubjectRunes, utf8.RuneCountInString(e.left[0].Subject))
	assert.Equal(t, maxTextRunes, utf8.RuneCountInString(e.left[0].Text))
	require.Len(t, e.facts, maxFacts)
	assert.Equal(t, maxTextRunes, utf8.RuneCountInString(e.facts[0].Statement))
	assert.Equal(t, maxTextRunes, utf8.RuneCountInString(e.facts[0].Why))
}

func TestAClippedTextEndsWithoutSpace(t *testing.T) {
	assert.Equal(t, "Run the", clip(" Run the benchmarks ", 8))
	assert.Equal(t, "Run", clip(" Run ", 8))
}

func TestTheSchemaOfTheSessionEndNamesEveryValueOfTheRecords(t *testing.T) {
	var schema struct {
		Required   []string `json:"required"`
		Properties struct {
			Facts struct {
				Items struct {
					Properties map[string]struct {
						Enum []string `json:"enum"`
					} `json:"properties"`
				} `json:"items"`
			} `json:"facts"`
		} `json:"properties"`
	}
	require.NoError(t, json.Unmarshal(endSchema, &schema))

	assert.Equal(t, []string{"facts", "summary", "threads_closed", "threads_left"}, schema.Required)
	fact := schema.Properties.Facts.Items.Properties
	assert.Equal(t, []string{"user", "organization", "project"}, fact["level"].Enum)
	assert.Equal(t, []string{"rule", "decision", "preference", "pitfall", "how-it-works", "pointer"}, fact["nature"].Enum)
	assert.Equal(t, []string{"said-by-user", "observed", "inferred"}, fact["origin"].Enum)
}
