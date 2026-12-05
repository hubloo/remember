package session

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/store"
)

// NewSummaryKeeper returns the records.KindKeeper of the summaries, which reads, restores, deletes
// and rewrites each with its document, both bound to the unit of work of the keeper.
func NewSummaryKeeper(summaries store.Repository[Summaries], documents store.Repository[search.Documents]) records.KindKeeper {
	return records.KindKeeper{Kind: store.KindSessionSummary, Keeper: func(tx store.Tx) records.Keeper {
		return &summaryKeeper{summaries: summaries(tx), documents: documents(tx)}
	}}
}

// NewThreadKeeper returns the records.KindKeeper of the threads, which reads, restores, deletes and
// rewrites each with its document, both bound to the unit of work of the keeper.
func NewThreadKeeper(threads store.Repository[Threads], documents store.Repository[search.Documents]) records.KindKeeper {
	return records.KindKeeper{Kind: store.KindThread, Keeper: func(tx store.Tx) records.Keeper {
		return &threadKeeper{threads: threads(tx), documents: documents(tx)}
	}}
}

// summaryKeeper is the records.Keeper of the summaries, in one unit of work.
type summaryKeeper struct {
	summaries Summaries
	documents search.Documents
}

func (k *summaryKeeper) Get(ctx context.Context, person int64, ids []int64) ([]records.Record, error) {
	summaries, err := k.summaries.Get(ctx, person, ids)
	if err != nil {
		return nil, err
	}
	all := make([]records.Record, len(summaries))
	for i, s := range summaries {
		all[i] = records.Record{
			ID: s.ID, Kind: store.KindSessionSummary, Level: levelOf(s.Project), Project: s.Project,
			CreatedAt: s.CreatedAt, Text: s.Text,
		}
	}
	return all, nil
}

// Restore writes the summary without a machine: the restore does not know it.
func (k *summaryKeeper) Restore(ctx context.Context, person int64, r records.Restored) (int64, error) {
	if id, found, err := k.summaries.Find(ctx, person, r.Project.Key, r.CreatedAt, r.Text); err != nil || found {
		return id, err
	}
	s := Summary{Session: r.Session, Project: r.Project, Text: r.Text, CreatedAt: r.CreatedAt}
	id, err := k.summaries.Add(ctx, person, s)
	if err != nil {
		return 0, err
	}
	s.ID = id
	if err := k.documents.Put(ctx, person, summaryDocument(s)); err != nil {
		return 0, fmt.Errorf("index a summary restored: %w", err)
	}
	return id, nil
}

func (k *summaryKeeper) Delete(ctx context.Context, person, id int64) (records.Text, error) {
	s, err := k.one(ctx, person, id)
	if err != nil {
		return records.Text{}, err
	}
	if err := k.summaries.Delete(ctx, person, id); err != nil {
		return records.Text{}, err
	}
	if err := k.documents.Delete(ctx, person, id); err != nil {
		return records.Text{}, fmt.Errorf("delete the document of a summary: %w", err)
	}
	return summaryText(s), nil
}

func (k *summaryKeeper) Texts(ctx context.Context, person int64, ids []int64) ([]records.Text, error) {
	summaries, err := k.summaries.Get(ctx, person, ids)
	if err != nil {
		return nil, err
	}
	texts := make([]records.Text, len(summaries))
	for i, s := range summaries {
		texts[i] = summaryText(s)
	}
	return texts, nil
}

// Rewrite keeps the text of the summary when t holds none.
func (k *summaryKeeper) Rewrite(ctx context.Context, person int64, t records.Text) error {
	s, err := k.one(ctx, person, t.ID)
	if err != nil {
		return err
	}
	if text, ok := t.Fields[records.FieldText]; ok {
		s.Text = text
	}
	if err := k.summaries.Update(ctx, person, s); err != nil {
		return err
	}
	if err := k.documents.Put(ctx, person, summaryDocument(s)); err != nil {
		return fmt.Errorf("index a summary rewritten: %w", err)
	}
	return nil
}

func (k *summaryKeeper) OfSessions(ctx context.Context, person int64, sessions []records.SessionKey) ([]int64, error) {
	return k.summaries.OfSessions(ctx, person, sessions)
}

// one returns the summary id of the person; records.ErrNotFound for none.
func (k *summaryKeeper) one(ctx context.Context, person, id int64) (Summary, error) {
	summaries, err := k.summaries.Get(ctx, person, []int64{id})
	if err != nil {
		return Summary{}, err
	}
	if len(summaries) == 0 {
		return Summary{}, records.ErrNotFound
	}
	return summaries[0], nil
}

// threadKeeper is the records.Keeper of the threads, in one unit of work.
type threadKeeper struct {
	threads   Threads
	documents search.Documents
}

func (k *threadKeeper) Get(ctx context.Context, person int64, ids []int64) ([]records.Record, error) {
	threads, err := k.threads.Get(ctx, person, ids)
	if err != nil {
		return nil, err
	}
	all := make([]records.Record, len(threads))
	for i, t := range threads {
		all[i] = records.Record{
			ID: t.ID, Kind: store.KindThread, Level: levelOf(t.Project), Project: t.Project,
			CreatedAt: t.CreatedAt, Text: threadRecordText(t),
		}
	}
	return all, nil
}

// Restore writes the thread open and without a machine, the first sentence of its text as its
// subject: the restore knows neither.
func (k *threadKeeper) Restore(ctx context.Context, person int64, r records.Restored) (int64, error) {
	if id, found, err := k.threads.Find(ctx, person, r.Project.Key, r.CreatedAt, r.Text); err != nil || found {
		return id, err
	}
	t := Thread{Session: r.Session, Project: r.Project, Subject: firstSentence(r.Text), Text: r.Text, CreatedAt: r.CreatedAt}
	id, err := k.threads.Add(ctx, person, t)
	if err != nil {
		return 0, err
	}
	t.ID = id
	if err := k.documents.Put(ctx, person, threadDocument(t)); err != nil {
		return 0, fmt.Errorf("index a thread restored: %w", err)
	}
	return id, nil
}

func (k *threadKeeper) Delete(ctx context.Context, person, id int64) (records.Text, error) {
	t, err := k.one(ctx, person, id)
	if err != nil {
		return records.Text{}, err
	}
	if err := k.threads.Delete(ctx, person, id); err != nil {
		return records.Text{}, err
	}
	if err := k.documents.Delete(ctx, person, id); err != nil {
		return records.Text{}, fmt.Errorf("delete the document of a thread: %w", err)
	}
	return threadText(t), nil
}

func (k *threadKeeper) Texts(ctx context.Context, person int64, ids []int64) ([]records.Text, error) {
	threads, err := k.threads.Get(ctx, person, ids)
	if err != nil {
		return nil, err
	}
	texts := make([]records.Text, len(threads))
	for i, t := range threads {
		texts[i] = threadText(t)
	}
	return texts, nil
}

// Rewrite keeps the subject or the text of the thread when t holds none; its document stays live
// as long as the thread is open.
func (k *threadKeeper) Rewrite(ctx context.Context, person int64, t records.Text) error {
	thread, err := k.one(ctx, person, t.ID)
	if err != nil {
		return err
	}
	if subject, ok := t.Fields[records.FieldSubject]; ok {
		thread.Subject = subject
	}
	if text, ok := t.Fields[records.FieldText]; ok {
		thread.Text = text
	}
	if err := k.threads.Update(ctx, person, thread); err != nil {
		return err
	}
	if err := k.documents.Put(ctx, person, threadDocument(thread)); err != nil {
		return fmt.Errorf("index a thread rewritten: %w", err)
	}
	return nil
}

func (k *threadKeeper) OfSessions(ctx context.Context, person int64, sessions []records.SessionKey) ([]int64, error) {
	return k.threads.OfSessions(ctx, person, sessions)
}

// one returns the thread id of the person; records.ErrNotFound for none.
func (k *threadKeeper) one(ctx context.Context, person, id int64) (Thread, error) {
	threads, err := k.threads.Get(ctx, person, []int64{id})
	if err != nil {
		return Thread{}, err
	}
	if len(threads) == 0 {
		return Thread{}, records.ErrNotFound
	}
	return threads[0], nil
}

// levelOf is the level of a summary or a thread written in p: the project, or the user outside
// any project.
func levelOf(p project.Project) records.Level {
	if p.IsZero() {
		return records.LevelUser
	}
	return records.LevelProject
}

// summaryDocument is the document of s in the index: its first sentence names it, its text is
// what the search reads.
func summaryDocument(s Summary) search.Document {
	return search.Document{
		ID: s.ID, Kind: store.KindSessionSummary, Project: s.Project.Key,
		Organization: s.Project.Organization, Session: s.Session, CreatedAt: s.CreatedAt, Text: s.Text,
		FirstLine: firstSentence(s.Text), Live: true,
	}
}

// threadDocument is the document of t in the index: its subject names it, its subject and its text
// are what the search reads, and it is live while t is open.
func threadDocument(t Thread) search.Document {
	return search.Document{
		ID: t.ID, Kind: store.KindThread, Project: t.Project.Key,
		Organization: t.Project.Organization, Session: t.Session, CreatedAt: t.CreatedAt,
		Text: t.Subject + "\n" + t.Text, FirstLine: t.Subject, Live: !t.Closed,
	}
}

func summaryText(s Summary) records.Text {
	return records.Text{
		ID: s.ID, Kind: store.KindSessionSummary, Session: s.Session,
		Fields: map[string]string{records.FieldText: s.Text},
	}
}

func threadText(t Thread) records.Text {
	return records.Text{
		ID: t.ID, Kind: store.KindThread, Session: t.Session,
		Fields: map[string]string{records.FieldSubject: t.Subject, records.FieldText: t.Text},
	}
}

// threadRecordText is t as `get` shows it: its subject, its text, and whether a later session
// closed it.
func threadRecordText(t Thread) string {
	text := t.Subject + "\n" + t.Text
	if t.Closed {
		text += "\nClosed by a later session."
	}
	return text
}

// firstSentence returns the first sentence of text, on one line: up to its first full stop,
// question or exclamation mark followed by a space, or its first line break, or the whole text.
func firstSentence(text string) string {
	text = strings.TrimSpace(text)
	runes := []rune(text)
	for i, r := range runes {
		switch {
		case r == '\n' || r == '\r':
			return strings.TrimSpace(string(runes[:i]))
		case (r == '.' || r == '?' || r == '!') && (i+1 == len(runes) || unicode.IsSpace(runes[i+1])):
			return string(runes[:i+1])
		}
	}
	return text
}
