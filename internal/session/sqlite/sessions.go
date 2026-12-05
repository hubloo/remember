package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/hubloo/remember/internal/journal"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/session"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// sessionColumns are the columns of a Session, in the order scanSession reads them.
const sessionColumns = "id, agent, session_id, machine_id, project_key, project_organization, project_name, " +
	"first_at, last_at, turns_received, turns_ended, end_asked"

// sessions keeps the sessions in the table sessions.
type sessions struct {
	conn storesqlite.Conn
}

func newSessions(conn storesqlite.Conn) session.Sessions {
	return &sessions{conn: conn}
}

// newJournalSessions is the binding of the sessions the journal asks for, so that storing a trace
// records its turn in its session in the same unit of work.
func newJournalSessions(conn storesqlite.Conn) journal.Sessions {
	return newSessions(conn)
}

// Receive makes the session at its first turn; a later turn moves its last turn and its turns
// received, and a turn at or below its turns received changes no row.
func (r *sessions) Receive(ctx context.Context, person int64, turn journal.Turn) (bool, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return false, err
	}
	res, err := r.conn.ExecContext(ctx, "INSERT INTO sessions (person_id, agent, session_id, machine_id, "+
		"project_key, project_organization, project_name, first_at, last_at, turns_received) "+
		"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) "+
		"ON CONFLICT (person_id, agent, session_id) DO UPDATE SET "+
		"last_at = max(last_at, excluded.last_at), turns_received = excluded.turns_received "+
		"WHERE excluded.turns_received > turns_received",
		person, turn.Session.Agent, turn.Session.ID, turn.Machine,
		turn.Project.Key, turn.Project.Organization, turn.Project.Name,
		nanos(turn.ReceivedAt), nanos(turn.ReceivedAt), turn.Index)
	if err != nil {
		return false, fmt.Errorf("receive a turn of a session: %w", err)
	}
	received, err := affected(res)
	if err != nil {
		return false, fmt.Errorf("receive a turn of a session: %w", err)
	}
	return received, nil
}

func (r *sessions) Get(ctx context.Context, person, id int64) (session.Session, error) {
	return r.one(ctx, "SELECT "+sessionColumns+" FROM sessions WHERE person_id = ? AND id = ?", person, id)
}

func (r *sessions) Find(ctx context.Context, person int64, key records.SessionKey) (session.Session, error) {
	return r.one(ctx, "SELECT "+sessionColumns+" FROM sessions WHERE person_id = ? AND agent = ? AND session_id = ?",
		person, key.Agent, key.ID)
}

func (r *sessions) AskEnd(ctx context.Context, person int64, key records.SessionKey, turnCount int) (bool, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return false, err
	}
	res, err := r.conn.ExecContext(ctx,
		"UPDATE sessions SET end_asked = max(end_asked, ?) WHERE person_id = ? AND agent = ? AND session_id = ?",
		turnCount, person, key.Agent, key.ID)
	if err != nil {
		return false, fmt.Errorf("ask for the end of a session: %w", err)
	}
	asked, err := affected(res)
	if err != nil {
		return false, fmt.Errorf("ask for the end of a session: %w", err)
	}
	return asked, nil
}

// Ended clears the end asked when turns covers it: an end asked for more turns than the end
// covered stays asked.
func (r *sessions) Ended(ctx context.Context, person, id int64, turns int) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	res, err := r.conn.ExecContext(ctx, "UPDATE sessions SET turns_ended = ?1, "+
		"end_asked = CASE WHEN end_asked <= ?1 THEN 0 ELSE end_asked END WHERE person_id = ?2 AND id = ?3",
		turns, person, id)
	if err != nil {
		return fmt.Errorf("end a session: %w", err)
	}
	ended, err := affected(res)
	if err != nil {
		return fmt.Errorf("end a session: %w", err)
	}
	if !ended {
		return session.ErrSessionNotFound
	}
	return nil
}

// Due reads the sessions with a turn their last end did not cover through their partial index,
// those whose last turn is the oldest first, and leaves out those the runner of the work in the
// background set aside under the name of the work and the key of their job.
func (r *sessions) Due(ctx context.Context, now time.Time, limit int) ([]records.Job, error) {
	return list(ctx, r.conn, scanJob, "find the ends due", "SELECT person_id, id FROM sessions "+
		"WHERE turns_received > turns_ended AND (end_asked > 0 OR last_at <= ?) AND NOT EXISTS ("+
		"SELECT 1 FROM job_attempts WHERE work = ? AND item_key = sessions.person_id || '/' || sessions.id "+
		"AND set_aside_at IS NOT NULL) ORDER BY last_at, id LIMIT ?",
		nanos(now.Add(-session.Silence)), session.WorkName, limit)
}

// one returns the one session query finds with args, or ErrSessionNotFound.
func (r *sessions) one(ctx context.Context, query string, args ...any) (session.Session, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return session.Session{}, err
	}
	s, err := scanSession(r.conn.QueryRowContext(ctx, query, args...).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return session.Session{}, session.ErrSessionNotFound
	}
	if err != nil {
		return session.Session{}, fmt.Errorf("find a session: %w", err)
	}
	return s, nil
}

// scanJob reads the job of a session from the columns person_id and id, with the Scan of a row.
func scanJob(scan func(dest ...any) error) (records.Job, error) {
	var j records.Job
	err := scan(&j.Person, &j.ID)
	return j, err //nolint:wrapcheck // its callers say what they read
}

// scanSession reads a session from the columns sessionColumns, with the Scan of a row.
func scanSession(scan func(dest ...any) error) (session.Session, error) {
	var s session.Session
	var key, organization, name string
	var first, last int64
	if err := scan(&s.ID, &s.Key.Agent, &s.Key.ID, &s.Machine, &key, &organization, &name,
		&first, &last, &s.TurnsReceived, &s.TurnsEnded, &s.EndAsked); err != nil {
		return session.Session{}, err //nolint:wrapcheck // its callers say what they read
	}
	s.Project = projectOf(key, organization, name)
	s.First, s.Last = timeOf(first), timeOf(last)
	return s, nil
}
