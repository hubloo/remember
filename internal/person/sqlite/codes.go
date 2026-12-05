package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/hubloo/remember/internal/person"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// codes keeps what the server knows of the pairing codes in the table pairing_codes.
type codes struct {
	conn storesqlite.Conn
}

func newCodes(conn storesqlite.Conn) person.CodeRepository {
	return &codes{conn: conn}
}

func (r *codes) Add(ctx context.Context, code person.Code) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	var usedAt sql.NullInt64
	if !code.UsedAt.IsZero() {
		usedAt = sql.NullInt64{Int64: nanos(code.UsedAt), Valid: true}
	}
	_, err := r.conn.ExecContext(ctx, `INSERT INTO pairing_codes
		(id, person_id, secret_sha256, created_at, expires_at, used_at, failed_attempts)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		code.ID, code.PersonID, code.SecretHash[:], nanos(code.CreatedAt), nanos(code.ExpiresAt), usedAt,
		code.FailedAttempts)
	if errors.Is(err, sqlite3.CONSTRAINT_FOREIGNKEY) {
		return person.ErrPersonNotFound
	}
	if err != nil {
		return fmt.Errorf("keep a pairing code: %w", err)
	}
	return nil
}

func (r *codes) Get(ctx context.Context, id string) (person.Code, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return person.Code{}, err
	}
	var code person.Code
	var hash []byte
	var createdAt, expiresAt int64
	var usedAt sql.NullInt64
	err := r.conn.QueryRowContext(ctx, `SELECT id, person_id, secret_sha256, created_at, expires_at, used_at,
		failed_attempts FROM pairing_codes WHERE id = ?`, id).Scan(
		&code.ID, &code.PersonID, &hash, &createdAt, &expiresAt, &usedAt, &code.FailedAttempts)
	if errors.Is(err, sql.ErrNoRows) {
		return person.Code{}, person.ErrCodeNotFound
	}
	if err != nil {
		return person.Code{}, fmt.Errorf("find a pairing code: %w", err)
	}
	if len(hash) != sha256.Size {
		return person.Code{}, fmt.Errorf("find a pairing code: its hash has %d bytes, not %d", len(hash), sha256.Size)
	}
	code.SecretHash = [sha256.Size]byte(hash)
	code.CreatedAt, code.ExpiresAt = timeOf(createdAt), timeOf(expiresAt)
	if usedAt.Valid {
		code.UsedAt = timeOf(usedAt.Int64)
	}
	return code, nil
}

func (r *codes) Fail(ctx context.Context, id string) error {
	return r.change(ctx, "count a wrong secret of a pairing code",
		"UPDATE pairing_codes SET failed_attempts = failed_attempts + 1 WHERE id = ?", id)
}

func (r *codes) Use(ctx context.Context, id string, usedAt time.Time) error {
	return r.change(ctx, "use a pairing code",
		"UPDATE pairing_codes SET used_at = ? WHERE id = ? AND used_at IS NULL", nanos(usedAt), id)
}

func (r *codes) Pending(ctx context.Context, now time.Time) (bool, error) {
	if err := r.conn.Outside(ctx); err != nil {
		return false, err
	}
	var pending bool
	if err := r.conn.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM pairing_codes WHERE "+pendingAt+")",
		nanos(now), person.MaxFailedAttempts).Scan(&pending); err != nil {
		return false, fmt.Errorf("tell whether a pairing code is pending: %w", err)
	}
	return pending, nil
}

func (r *codes) Prune(ctx context.Context, now time.Time) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	if _, err := r.conn.ExecContext(ctx, "DELETE FROM pairing_codes WHERE NOT ("+pendingAt+")",
		nanos(now), person.MaxFailedAttempts); err != nil {
		return fmt.Errorf("prune the pairing codes: %w", err)
	}
	return nil
}

// pendingAt is the condition of a code pending at the time of its first argument, with the
// failed attempts that burn it as its second (person.CodeRepository.Pending).
const pendingAt = "used_at IS NULL AND expires_at > ? AND failed_attempts < ?"

// change runs the statement query with args, which changes the one code it names, or
// ErrCodeNotFound when it changed none; what says what it does.
func (r *codes) change(ctx context.Context, what, query string, args ...any) error {
	if err := r.conn.Outside(ctx); err != nil {
		return err
	}
	res, err := r.conn.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	changed, err := affected(res)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if !changed {
		return person.ErrCodeNotFound
	}
	return nil
}
