package session

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	adksession "google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/session/database"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/zhimoe/aglet/internal/config"
	"github.com/zhimoe/aglet/internal/textutil"
)

// Info is a lightweight session listing entry.
type Info struct {
	ID        string
	Name      string
	UpdatedAt time.Time
	Events    int
	Preview   string
}

// Store owns the SQLite session service.
type Store struct {
	Service adksession.Service
	DB      *gorm.DB
	AppName string
	UserID  string
}

// Open creates the session DB and runs migrations.
func Open(dbPath, appName, userID string) (*Store, error) {
	if appName == "" {
		appName = config.AppName
	}
	if userID == "" {
		userID = "local"
	}
	path, err := filepath.Abs(config.ExpandPath(dbPath))
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create session dir: %w", err)
	}
	sqlitePath := filepath.ToSlash(path)
	if !strings.HasPrefix(sqlitePath, "/") {
		sqlitePath = "/" + sqlitePath
	}
	dsn := url.URL{Scheme: "file", Path: sqlitePath, RawQuery: "_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_txlock=immediate"}
	db, err := gorm.Open(sqlite.Open(dsn.String()), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		return nil, fmt.Errorf("open session db: %w", err)
	}
	store := &Store{DB: db, AppName: appName, UserID: userID}
	if err := enableWAL(db); err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("enable session WAL: %w", err)
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		svc, err := database.NewSessionServiceFromDB(tx)
		if err != nil {
			return err
		}
		if err := database.AutoMigrate(svc); err != nil {
			return err
		}
		if err := tx.Exec("CREATE INDEX IF NOT EXISTS aglet_events_session ON events(app_name, user_id, session_id, author, timestamp, id)").Error; err != nil {
			return err
		}
		return tx.AutoMigrate(&sessionName{})
	}); err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("migrate session db: %w", err)
	}
	store.Service, err = database.NewSessionServiceFromDB(db)
	if err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("create session service: %w", err)
	}
	return store, nil
}

// WAL mode persists on the database file. Enabling it on every pooled
// connection can race the first transition and fail before busy_timeout waits.
func enableWAL(db *gorm.DB) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		var mode string
		err := db.WithContext(ctx).Raw("PRAGMA journal_mode = WAL").Scan(&mode).Error
		if err == nil {
			if mode != "wal" {
				return fmt.Errorf("SQLite returned journal mode %q", mode)
			}
			return nil
		}
		code, ok := errors.AsType[interface {
			error
			Code() int
		}](err)
		if !ok || code.Code()&0xff != sqlite3.SQLITE_BUSY && code.Code()&0xff != sqlite3.SQLITE_LOCKED {
			return err
		}
		select {
		case <-ctx.Done():
			return errors.Join(ctx.Err(), err)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// Ensure returns an existing session ID or creates a new session (with the
// provided ID if non-empty).
func (s *Store) Ensure(ctx context.Context, id string) (string, error) {
	if id != "" {
		exists, err := s.Exists(ctx, id)
		if err != nil {
			return "", err
		}
		if exists {
			return id, nil
		}
	}
	created, err := s.Service.Create(ctx, &adksession.CreateRequest{
		AppName: s.AppName, UserID: s.UserID, SessionID: id,
	})
	if err != nil {
		if id != "" {
			if exists, _ := s.Exists(ctx, id); exists {
				return id, nil
			}
		}
		return "", fmt.Errorf("create session: %w", err)
	}
	return created.Session.ID(), nil
}

// Exists checks for a session without loading its events.
func (s *Store) Exists(ctx context.Context, id string) (bool, error) {
	var found string
	err := s.DB.WithContext(ctx).Table("sessions").Select("id").
		Where("app_name = ? AND user_id = ? AND id = ?", s.AppName, s.UserID, id).Take(&found).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return err == nil, err
}

// LatestID returns the newest updated session, or an empty ID when there are none.
func (s *Store) LatestID(ctx context.Context) (string, error) {
	var id string
	// Normalize the UTC offset separately from fractional seconds. SQLite's
	// date functions round fractional seconds to milliseconds.
	err := s.DB.WithContext(ctx).Raw(`
		SELECT id FROM sessions WHERE app_name = ? AND user_id = ?
		ORDER BY unixepoch(substr(update_time, 1, 19) ||
			CASE WHEN substr(update_time, -6, 1) IN ('+', '-') THEN substr(update_time, -6) ELSE 'Z' END) DESC,
			CASE WHEN substr(update_time, 20, 1) = '.' THEN CAST(substr(update_time, 20) AS REAL) ELSE 0 END DESC,
			id DESC LIMIT 1`, s.AppName, s.UserID).Scan(&id).Error
	return id, err
}

// List returns summaries ordered oldest to newest, without loading event bodies.
func (s *Store) List(ctx context.Context) ([]Info, error) {
	var out []Info
	// The events and sessions tables are managed by ADK's database service.
	err := s.DB.WithContext(ctx).Raw(`
		SELECT s.id, s.update_time AS updated_at, coalesce(n.name, '') AS name,
			(SELECT count(*) FROM events e
			 WHERE e.app_name = s.app_name AND e.user_id = s.user_id AND e.session_id = s.id) AS events,
			coalesce((SELECT json_extract(p.value, '$.text') FROM events e, json_each(e.content, '$.parts') p
			 WHERE e.app_name = s.app_name AND e.user_id = s.user_id AND e.session_id = s.id
			   AND e.author = 'user' AND json_extract(p.value, '$.text') != ''
			 ORDER BY e.timestamp, e.id, p.key LIMIT 1), '') AS preview
		FROM sessions s LEFT JOIN aglet_session_names n
			ON n.app_name = s.app_name AND n.user_id = s.user_id AND n.session_id = s.id
		WHERE s.app_name = ? AND s.user_id = ?`, s.AppName, s.UserID).Scan(&out).Error
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Preview = textutil.ClipRunes(strings.Join(strings.Fields(out[i].Preview), " "), 100, "...")
	}
	slices.SortFunc(out, func(a, b Info) int {
		return cmp.Or(a.UpdatedAt.Compare(b.UpdatedAt), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

func (s *Store) Get(ctx context.Context, id string) (adksession.Session, error) {
	res, err := s.Service.Get(ctx, &adksession.GetRequest{
		AppName: s.AppName, UserID: s.UserID, SessionID: id,
	})
	if err != nil {
		return nil, err
	}
	return res.Session, nil
}

func (s *Store) Close() error {
	if s == nil || s.DB == nil {
		return nil
	}
	sqlDB, err := s.DB.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}
