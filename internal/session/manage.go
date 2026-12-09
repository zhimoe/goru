package session

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	adksession "google.golang.org/adk/v2/session"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type sessionName struct {
	AppName   string `gorm:"primaryKey"`
	UserID    string `gorm:"primaryKey"`
	SessionID string `gorm:"primaryKey"`
	Name      string
}

func (sessionName) TableName() string { return "aglet_session_names" }

type Export struct {
	ID        string              `json:"id"`
	Name      string              `json:"name,omitempty"`
	UpdatedAt time.Time           `json:"updated_at"`
	State     map[string]any      `json:"state"`
	Events    []*adksession.Event `json:"events"`
}

func (s *Store) Export(ctx context.Context, id string) (Export, error) {
	sess, err := s.Get(ctx, id)
	if err != nil {
		return Export{}, err
	}
	var name sessionName
	err = s.DB.WithContext(ctx).Where(&sessionName{AppName: s.AppName, UserID: s.UserID, SessionID: id}).Take(&name).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return Export{}, err
	}
	return Export{ID: id, Name: name.Name, UpdatedAt: sess.LastUpdateTime(),
		State: maps.Collect(sess.State().All()), Events: slices.Collect(sess.Events().All())}, nil
}

func (s *Store) Rename(ctx context.Context, id, name string) error {
	name = strings.TrimSpace(name)
	if id == "" || name == "" {
		return fmt.Errorf("session ID and name are required")
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		scoped := *s
		scoped.DB = tx
		exists, err := scoped.Exists(ctx, id)
		if err != nil {
			return err
		}
		if !exists {
			return adksession.ErrNotFound
		}
		row := sessionName{AppName: s.AppName, UserID: s.UserID, SessionID: id, Name: name}
		return tx.Clauses(clause.OnConflict{DoUpdates: clause.AssignmentColumns([]string{"name"})}).Create(&row).Error
	})
}

func (s *Store) Delete(ctx context.Context, id string) error {
	if id == "" {
		return fmt.Errorf("session ID is required")
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := "app_name = ? AND user_id = ?"
		args := []any{s.AppName, s.UserID, id}
		result := tx.Exec("DELETE FROM sessions WHERE "+query+" AND id = ?", args...)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return adksession.ErrNotFound
		}
		// The event table uses an ON DELETE CASCADE foreign key. Keep explicit
		// cleanup for stores created before that constraint existed.
		if err := tx.Exec("DELETE FROM events WHERE "+query+" AND session_id = ?", args...).Error; err != nil {
			return err
		}
		return tx.Where(query+" AND session_id = ?", args...).Delete(&sessionName{}).Error
	})
}

// Fork copies a session and its events as one transaction. Event IDs are scoped
// to the session, so preserving them also preserves references in ADK state.
func (s *Store) Fork(ctx context.Context, sourceID, newID string) (string, error) {
	if sourceID == "" {
		return "", fmt.Errorf("source session ID is required")
	}
	if newID == "" {
		newID = rand.Text()
	}
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		result := tx.Exec(`
			INSERT INTO sessions (app_name, user_id, id, state, create_time, update_time)
			SELECT app_name, user_id, ?, state, ?, ? FROM sessions
			WHERE app_name = ? AND user_id = ? AND id = ?`,
			newID, now, now, s.AppName, s.UserID, sourceID)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return adksession.ErrNotFound
		}
		columns, err := tx.Migrator().ColumnTypes("events")
		if err != nil {
			return err
		}
		target := make([]string, 0, len(columns))
		source := make([]string, 0, len(columns))
		for _, column := range columns {
			name := column.Name()
			quoted := `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
			target = append(target, quoted)
			if name == "session_id" {
				quoted = "?"
			}
			source = append(source, quoted)
		}
		query := "INSERT INTO events (" + strings.Join(target, ", ") + ") SELECT " + strings.Join(source, ", ") +
			" FROM events WHERE app_name = ? AND user_id = ? AND session_id = ?"
		return tx.Exec(query, newID, s.AppName, s.UserID, sourceID).Error
	})
	if err != nil {
		return "", err
	}
	return newID, nil
}
