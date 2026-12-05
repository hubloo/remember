package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/hubloo/remember/internal/journal"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// traces keeps the pending traces in the table traces.
type traces struct {
	conn storesqlite.Conn
}

func newTraces(conn storesqlite.Conn) journal.Traces {
	return &traces{conn: conn}
}

// storedTrace is the JSON of the column trace: what a trace holds beyond the columns that name
// its turn. Its times are Unix nanoseconds in UTC, 0 for none.
type storedTrace struct {
	Project         storedProject  `json:"project"`
	StartedAt       int64          `json:"started_at"`
	EndedAt         int64          `json:"ended_at"`
	UserMessage     string         `json:"user_message"`
	PreviousMessage string         `json:"previous_message"`
	Actions         []storedAction `json:"actions"`
	Answer          string         `json:"answer"`
	FilesTouched    []string       `json:"files_touched"`
}

type storedProject struct {
	Key          string `json:"key"`
	Organization string `json:"organization"`
	Name         string `json:"name"`
}

type storedAction struct {
	Tool   string `json:"tool"`
	Input  string `json:"input"`
	Output string `json:"output"`
	Failed bool   `json:"failed"`
}

func (r *traces) Add(ctx context.Context, person, machine int64, t journal.Trace) (int64, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return 0, err
	}
	encoded, err := encodeTrace(t)
	if err != nil {
		return 0, err
	}
	var id int64
	err = r.conn.QueryRowContext(ctx, `INSERT INTO traces
		(person_id, machine_id, agent, session_id, turn_index, trace)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (person_id, agent, session_id, turn_index) DO NOTHING
		RETURNING id`,
		person, machine, t.Session.Agent, t.Session.ID, t.Turn, encoded).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		// The turn is held already: the trace sent first stays.
		err = r.conn.QueryRowContext(ctx, `SELECT id FROM traces
			WHERE person_id = ? AND agent = ? AND session_id = ? AND turn_index = ?`,
			person, t.Session.Agent, t.Session.ID, t.Turn).Scan(&id)
	}
	if err != nil {
		return 0, fmt.Errorf("keep a trace: %w", err)
	}
	return id, nil
}

func (r *traces) Get(ctx context.Context, person, id int64) (journal.Pending, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return journal.Pending{}, err
	}
	p := journal.Pending{ID: id}
	var encoded string
	err := r.conn.QueryRowContext(ctx, `SELECT machine_id, agent, session_id, turn_index, trace
		FROM traces WHERE id = ? AND person_id = ?`, id, person).
		Scan(&p.Machine, &p.Trace.Session.Agent, &p.Trace.Session.ID, &p.Trace.Turn, &encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return journal.Pending{}, journal.ErrTraceNotFound
	}
	if err != nil {
		return journal.Pending{}, fmt.Errorf("read a trace: %w", err)
	}
	if err := decodeTrace(encoded, &p.Trace); err != nil {
		return journal.Pending{}, err
	}
	return p, nil
}

func (r *traces) Delete(ctx context.Context, person, id int64) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	result, err := r.conn.ExecContext(ctx, "DELETE FROM traces WHERE id = ? AND person_id = ?", id, person)
	if err != nil {
		return fmt.Errorf("delete a trace: %w", err)
	}
	return affected(result, "delete a trace", journal.ErrTraceNotFound)
}

func (r *traces) Pending(ctx context.Context, person int64, session records.SessionKey) (int, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return 0, err
	}
	var n int
	if err := r.conn.QueryRowContext(ctx, `SELECT count(*) FROM traces AS t
		WHERE t.person_id = ? AND t.agent = ? AND t.session_id = ? AND NOT `+setAside,
		person, session.Agent, session.ID, journal.WorkName).Scan(&n); err != nil {
		return 0, fmt.Errorf("count the pending traces of a session: %w", err)
	}
	return n, nil
}

// setAside is the condition of a trace t set aside: the runner of the work in the background keeps
// its attempts in job_attempts, under the name of the work, the parameter, and the key of its
// records.Job.
const setAside = `EXISTS (SELECT 1 FROM job_attempts AS a
	WHERE a.work = ? AND a.item_key = t.person_id || '/' || t.id AND a.set_aside_at IS NOT NULL)`

// Due reads the rows in the order of their ids, which AUTOINCREMENT gives in the order the traces
// were kept.
func (r *traces) Due(ctx context.Context, limit int) ([]records.Job, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, nil
	}
	rows, err := r.conn.QueryContext(ctx, `SELECT t.person_id, t.id FROM traces AS t
		WHERE NOT `+setAside+` ORDER BY t.id LIMIT ?`, journal.WorkName, limit)
	if err != nil {
		return nil, fmt.Errorf("find the pending traces: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var jobs []records.Job
	for rows.Next() {
		var j records.Job
		if err := rows.Scan(&j.Person, &j.ID); err != nil {
			return nil, fmt.Errorf("find the pending traces: %w", err)
		}
		jobs = append(jobs, j)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("find the pending traces: %w", err)
	}
	return jobs, nil
}

func encodeTrace(t journal.Trace) (string, error) {
	stored := storedTrace{
		Project:         storedProject(t.Project),
		StartedAt:       unixNano(t.StartedAt),
		EndedAt:         unixNano(t.EndedAt),
		UserMessage:     t.UserMessage,
		PreviousMessage: t.PreviousMessage,
		Answer:          t.Answer,
		FilesTouched:    t.FilesTouched,
	}
	for _, a := range t.Actions {
		stored.Actions = append(stored.Actions, storedAction(a))
	}
	encoded, err := json.Marshal(stored)
	if err != nil {
		return "", fmt.Errorf("encode a trace: %w", err)
	}
	return string(encoded), nil
}

// decodeTrace fills t with the trace encoded holds, beyond its session and its turn.
func decodeTrace(encoded string, t *journal.Trace) error {
	var stored storedTrace
	if err := json.Unmarshal([]byte(encoded), &stored); err != nil {
		return fmt.Errorf("decode a trace: %w", err)
	}
	t.Project = project.Project(stored.Project)
	t.StartedAt = fromUnixNano(stored.StartedAt)
	t.EndedAt = fromUnixNano(stored.EndedAt)
	t.UserMessage = stored.UserMessage
	t.PreviousMessage = stored.PreviousMessage
	t.Answer = stored.Answer
	if len(stored.FilesTouched) > 0 {
		t.FilesTouched = stored.FilesTouched
	}
	for _, a := range stored.Actions {
		t.Actions = append(t.Actions, journal.Action(a))
	}
	return nil
}

// unixNano returns t in Unix nanoseconds, 0 for the zero time.
func unixNano(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixNano()
}

// fromUnixNano returns the time of n Unix nanoseconds in UTC, the zero time for 0.
func fromUnixNano(n int64) time.Time {
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, n).UTC()
}
