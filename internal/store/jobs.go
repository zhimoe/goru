package store

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"github.com/zhimoe/goru/internal/protocol"
	"time"
)

// A workspace has one serving instance. Only jobs which have never started
// can be redelivered. Replaying a claimed tool batch could duplicate writes.
type Job struct {
	Run                         protocol.TurnRun
	Prompt, Schema, Key, Digest string
	Mode, Provider, Model       string
	Images                      []protocol.ImageAttachment
}
type JobStore interface {
	Enqueue(context.Context, Job) error
	LookupKey(context.Context, string, string) (string, string, error)
	Lease(context.Context, Job, string) error
	FinishJob(context.Context, protocol.TurnRun, string) error
	RecoverJobs(context.Context) ([]Job, error)
}

var ErrJobBusy = errors.New("job already claimed")

func (s *SQLiteStore) LookupKey(ctx context.Context, id, key string) (string, string, error) {
	if err := s.checkOwner(ctx, id); err != nil {
		return "", "", err
	}
	var turn, digest string
	err := s.db.QueryRowContext(ctx, "SELECT turn_id,digest FROM request_keys WHERE session_id=? AND request_key=?", id, key).Scan(&turn, &digest)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return turn, digest, err
}
func (s *SQLiteStore) Enqueue(ctx context.Context, j Job) (err error) {
	r := j.Run
	if err := s.checkOwner(ctx, r.SessionID); err != nil {
		return err
	}
	if err := r.Validate(); err != nil {
		return err
	}
	data, err := json.Marshal(j)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if e := tx.Rollback(); e != nil && !errors.Is(e, sql.ErrTxDone) {
			err = errors.Join(err, e)
		}
	}()
	res, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO turn_jobs(session_id,turn_id,payload) VALUES(?,?,?)", r.SessionID, r.TurnID, data)
	if err != nil {
		return err
	}
	if n, e := res.RowsAffected(); e != nil {
		return e
	} else if n == 0 {
		return ErrJobBusy
	}
	if j.Key != "" {
		res, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO request_keys VALUES(?,?,?,?)", r.SessionID, j.Key, j.Digest, r.TurnID)
		if err != nil {
			return err
		}
		if n, e := res.RowsAffected(); e != nil {
			return e
		} else if n == 0 {
			return ErrJobBusy
		}
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO turn_runs VALUES(?,?,?,?,?,?)", r.TurnID, r.SessionID, r.Status, "", r.CreatedAt.UnixNano(), 0)
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (s *SQLiteStore) Lease(ctx context.Context, j Job, owner string) error {
	if err := s.checkOwner(ctx, j.Run.SessionID); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, "UPDATE turn_jobs SET owner=?,lease=? WHERE session_id=? AND turn_id=? AND (owner='' OR owner=?)", owner, time.Now().Add(time.Minute).Unix(), j.Run.SessionID, j.Run.TurnID, owner)
	if err != nil {
		return err
	}
	if n, e := res.RowsAffected(); e != nil {
		return e
	} else if n == 0 {
		return ErrJobBusy
	}
	return nil
}
func (s *SQLiteStore) FinishJob(ctx context.Context, r protocol.TurnRun, owner string) (err error) {
	if err := s.checkOwner(ctx, r.SessionID); err != nil {
		return err
	}
	if err := r.Validate(); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if e := tx.Rollback(); e != nil && !errors.Is(e, sql.ErrTxDone) {
			err = errors.Join(err, e)
		}
	}()
	res, err := tx.ExecContext(ctx, "DELETE FROM turn_jobs WHERE session_id=? AND turn_id=? AND owner=?", r.SessionID, r.TurnID, owner)
	if err != nil {
		return err
	}
	if n, e := res.RowsAffected(); e != nil {
		return e
	} else if n == 0 {
		return ErrJobBusy
	}
	_, err = tx.ExecContext(ctx, "UPDATE turn_runs SET status=?,stop_reason=?,finished_at=? WHERE turn_id=?", r.Status, r.StopReason, r.FinishedAt.UnixNano(), r.TurnID)
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (s *SQLiteStore) RecoverJobs(ctx context.Context) (result []Job, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() {
		if e := tx.Rollback(); e != nil && !errors.Is(e, sql.ErrTxDone) {
			err = errors.Join(err, e)
		}
	}()
	const expired = "SELECT turn_id FROM turn_jobs JOIN sessions ON sessions.id=turn_jobs.session_id WHERE owner<>'' AND lease<? AND (?='' OR workspace=?)"
	args := []any{time.Now().Unix(), s.workspace, s.workspace}
	_, err = tx.ExecContext(ctx, "UPDATE turn_runs SET status='interrupted',stop_reason='lease_expired' WHERE turn_id IN ("+expired+")", args...)
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM turn_jobs WHERE turn_id IN ("+expired+")", args...)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT payload FROM turn_jobs JOIN sessions ON sessions.id=turn_jobs.session_id WHERE owner='' AND (?='' OR workspace=?)", s.workspace, s.workspace)
	if err != nil {
		return nil, err
	}
	defer func() {
		if e := rows.Close(); err == nil {
			err = e
		}
	}()
	var jobs []Job
	for rows.Next() {
		var b []byte
		var j Job
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(b, &j); err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return jobs, tx.Commit()
}

// AppendMessage consumes the row with the same ID in the message transaction.
type SteerQueue interface {
	QueueSteer(context.Context, string, string, string) error
	PendingSteers(context.Context, string) ([]protocol.Message, error)
}

func (s *SQLiteStore) QueueSteer(ctx context.Context, sid, id, text string) error {
	if _, err := s.GetSession(ctx, sid); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, "INSERT INTO queued_steers(id,session_id,instruction) VALUES(?,?,?)", id, sid, text)
	return err
}
func (s *SQLiteStore) PendingSteers(ctx context.Context, sid string) (result []protocol.Message, err error) {
	if err := s.checkOwner(ctx, sid); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id,instruction FROM queued_steers WHERE session_id=? ORDER BY rowid", sid)
	if err != nil {
		return nil, err
	}
	defer func() {
		if e := rows.Close(); err == nil {
			err = e
		}
	}()
	var list []protocol.Message
	for rows.Next() {
		var msg protocol.Message
		if err := rows.Scan(&msg.ID, &msg.Content); err != nil {
			return nil, err
		}
		list = append(list, msg)
	}
	return list, rows.Err()
}
