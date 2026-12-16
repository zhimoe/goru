package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhimoe/mote/internal/protocol"
)

func seedSearchBranch(t *testing.T, st Store, workspace string) {
	t.Helper()
	ctx := t.Context()
	now := time.Now().UTC()
	if err := st.CreateSession(ctx, protocol.Session{ID: "branch", Workspace: workspace, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	msgs := []protocol.Message{
		{ID: "m1", SessionID: "branch", Role: protocol.RoleUser, Content: "Alpha beta old", CreatedAt: now.Add(time.Second)},
		{
			ID: "m2", ParentID: "m1", SessionID: "branch", Role: protocol.RoleAssistant,
			ToolCalls: []protocol.ToolCall{{ID: "c1", Name: "read_file", Arguments: map[string]any{"path": "secret.txt"}}},
			CreatedAt: now.Add(2 * time.Second),
		},
		{
			ID: "m3", ParentID: "m2", SessionID: "branch", Role: protocol.RoleTool,
			ToolRes:   &protocol.ToolResult{ToolCallID: "c1", Name: "read_file", Content: "found needle in tool output 工具输出"},
			CreatedAt: now.Add(3 * time.Second),
		},
		{ID: "m4", ParentID: "m3", SessionID: "branch", Role: protocol.RoleUser, Content: "Latest NEEDLE pointer 最新指针", CreatedAt: now.Add(4 * time.Second)},
		{ID: "m5", ParentID: "m2", SessionID: "branch", Role: protocol.RoleAssistant, Content: "needle on fork", CreatedAt: now.Add(5 * time.Second)},
	}
	for _, msg := range msgs {
		if err := st.AppendMessage(ctx, msg); err != nil {
			t.Fatalf("AppendMessage %s: %v", msg.ID, err)
		}
	}
}

func TestSearchBranch(t *testing.T) {
	ctx := t.Context()
	for name, open := range map[string]func(t *testing.T) Store{
		"memory": func(t *testing.T) Store { return NewMemory() },
		"sqlite": func(t *testing.T) Store {
			ws := t.TempDir()
			st, err := NewWorkspaceSQLite(filepath.Join(t.TempDir(), "branch.db"), ws)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.Close() })
			return st
		},
	} {
		t.Run(name, func(t *testing.T) {
			st := open(t)
			ws := ""
			if sq, ok := st.(*SQLiteStore); ok {
				ws = sq.workspace
			}
			seedSearchBranch(t, st, ws)

			ids := func(msgs []protocol.Message) string {
				parts := make([]string, len(msgs))
				for i, m := range msgs {
					parts[i] = m.ID
				}
				return strings.Join(parts, ",")
			}
			check := func(head, query string, limit int, want string) {
				t.Helper()
				got, err := st.SearchBranch(ctx, "branch", head, query, limit)
				if err != nil {
					t.Fatalf("SearchBranch(%q, %q): %v", head, query, err)
				}
				if ids(got) != want {
					t.Fatalf("SearchBranch(%q, %q) = %s, want %s", head, query, ids(got), want)
				}
			}

			check("m4", "needle", 50, "m4,m3")
			check("m4", "NEEDLE", 50, "m4,m3")
			check("m4", "ne", 50, "m4,m3")
			check("m4", "alpha beta", 50, "m1")
			check("m4", "needle pointer", 50, "m4")
			check("m4", "read_file secret.txt", 50, "m2")
			check("m4", "工具输出", 50, "m3")
			check("m4", "工具", 50, "m3")
			check("m4", "needle 工具", 50, "m3")
			check("m4", "needle", 1, "m4")
			check("m4", "missingterm", 50, "")
			check("m4", "   ", 50, "")
			// Fork isolation: m4 is on the main branch, m5 is on a fork from m2.
			check("m4", "needle", 50, "m4,m3")
			check("m5", "needle", 50, "m5")
			check("", "needle", 50, "m5")

			got, err := st.SearchBranch(ctx, "branch", "m4", "read_file", 50)
			if err != nil || len(got) != 1 || got[0].Role != protocol.RoleAssistant || len(got[0].ToolCalls) != 1 || got[0].ToolCalls[0].Name != "read_file" {
				t.Fatalf("tool call hit = %+v, %v", got, err)
			}
			got, err = st.SearchBranch(ctx, "branch", "m4", "工具输出", 50)
			if err != nil || len(got) != 1 || got[0].ToolRes == nil || !strings.Contains(got[0].ToolRes.Content, "工具输出") {
				t.Fatalf("tool result hit = %+v, %v", got, err)
			}

			if _, err := st.SearchBranch(ctx, "branch", "missing", "needle", 50); !errors.Is(err, ErrInvalidBranch) {
				t.Fatalf("invalid head error = %v", err)
			}
			if _, err := st.SearchBranch(ctx, "other", "", "needle", 50); !errors.Is(err, ErrNotFound) {
				t.Fatalf("unknown session error = %v", err)
			}
		})
	}
}

func TestSearchBranchMigratesLegacyDatabase(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy.db")
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = raw.Exec(`
CREATE TABLE sessions (
	id TEXT PRIMARY KEY, title TEXT NOT NULL DEFAULT '', workspace TEXT NOT NULL DEFAULT '',
	provider TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '', head_event_id TEXT NOT NULL DEFAULT '',
	parent_session TEXT NOT NULL DEFAULT '', agent_profile TEXT NOT NULL DEFAULT '', permission_mode TEXT NOT NULL DEFAULT '',
	settings_json TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, updated_at TEXT NOT NULL
);
CREATE TABLE messages (
	id TEXT PRIMARY KEY, parent_id TEXT NOT NULL DEFAULT '', session_id TEXT NOT NULL, role TEXT NOT NULL,
	content TEXT NOT NULL DEFAULT '', thinking TEXT NOT NULL DEFAULT '', images_json TEXT NOT NULL DEFAULT '',
	tool_calls_json TEXT NOT NULL DEFAULT '', tool_result_json TEXT NOT NULL DEFAULT '', kind TEXT NOT NULL DEFAULT '',
	metadata_json TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL
);
INSERT INTO sessions (id, workspace, head_event_id, created_at, updated_at) VALUES ('legacy', '', 'm2', ?, ?);
INSERT INTO messages (id, session_id, role, content, thinking, created_at) VALUES ('m1', 'legacy', 'assistant', 'legacy needle content', 'thinking目标', ?);
INSERT INTO messages (id, parent_id, session_id, role, content, tool_result_json, created_at) VALUES ('m2', 'm1', 'legacy', 'tool', '', '{"content":"legacy tool needle","name":"read_file"}', ?);
`, now, now, now, now)
	if err != nil {
		t.Fatalf("create legacy schema: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	st, err := NewSQLite(dbPath)
	if err != nil {
		t.Fatalf("NewSQLite migrate legacy db: %v", err)
	}
	defer st.Close()
	ctx := context.Background()
	got, err := st.SearchBranch(ctx, "legacy", "", "needle", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "m2" || got[1].ID != "m1" {
		t.Fatalf("legacy search hits = %+v", got)
	}
	got, err = st.SearchBranch(ctx, "legacy", "", "thinking目标", 10)
	if err != nil || len(got) != 1 || got[0].ID != "m1" {
		t.Fatalf("legacy thinking search = %+v, %v", got, err)
	}
	got, err = st.SearchBranch(ctx, "legacy", "", "目标", 10)
	if err != nil || len(got) != 1 || got[0].ID != "m1" {
		t.Fatalf("legacy short search = %+v, %v", got, err)
	}
}
