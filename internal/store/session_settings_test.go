package store

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/zhimoe/mote/internal/protocol"
)

func TestSessionSettingsPersistence(t *testing.T) {
	settings := protocol.SessionSettings{
		ThinkingLevel:     "high",
		DisabledTools:     []string{"glob", "read_file"},
		PlanActive:        true,
		PlanPrevMode:      "auto",
		PlanDraft:         "draft plan",
		PlanItems:         []protocol.PlanItem{{ID: "1", Title: "inspect", Status: "in_progress"}},
		AgentScopeSet:     true,
		AgentAllowedSet:   true,
		AgentAllowedTools: []string{"read_file"},
		AgentMode:         "plan",
		AgentReadOnly:     true,
		AgentDepth:        2,
		AgentIsolated:     true,
	}
	now := time.Now().UTC()
	create := func(t *testing.T, st Store, ws string) {
		t.Helper()
		if err := st.CreateSession(t.Context(), protocol.Session{ID: "settings", Title: "Settings", Workspace: ws, Provider: "deepseek", Model: "deepseek-flash", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := st.UpdateSessionSettings(t.Context(), ws, "settings", "openai", "o4-mini", settings); err != nil {
			t.Fatal(err)
		}
		got, err := st.GetSession(t.Context(), "settings")
		if err != nil {
			t.Fatal(err)
		}
		if got.Provider != "openai" || got.Model != "o4-mini" {
			t.Fatalf("provider/model = %s/%s", got.Provider, got.Model)
		}
		if got.Settings.ThinkingLevel != "high" || !got.Settings.PlanActive || got.Settings.PlanDraft != "draft plan" ||
			len(got.Settings.PlanItems) != 1 || got.Settings.PlanItems[0].Title != "inspect" ||
			!got.Settings.AgentScopeSet || !got.Settings.AgentAllowedSet || !got.Settings.AgentIsolated ||
			!slices.Equal(got.Settings.DisabledTools, []string{"glob", "read_file"}) ||
			!slices.Equal(got.Settings.AgentAllowedTools, []string{"read_file"}) {
			t.Fatalf("settings = %+v", got.Settings)
		}
		list, err := st.ListSessions(t.Context(), 10)
		if err != nil || len(list) != 1 || list[0].Settings.ThinkingLevel != "high" {
			t.Fatalf("listed = %+v, %v", list, err)
		}
	}

	t.Run("memory", func(t *testing.T) {
		st := NewMemory()
		t.Cleanup(func() { _ = st.Close() })
		create(t, st, "ws")
	})
	t.Run("sqlite", func(t *testing.T) {
		ws := "ws"
		path := filepath.Join(t.TempDir(), "settings.db")
		st, err := NewWorkspaceSQLite(path, ws)
		if err != nil {
			t.Fatal(err)
		}
		create(t, st, ws)
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		reopened, err := NewWorkspaceSQLite(path, ws)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = reopened.Close() })
		got, err := reopened.GetSession(t.Context(), "settings")
		if err != nil {
			t.Fatal(err)
		}
		if got.Settings.PlanDraft != "draft plan" || !got.Settings.AgentIsolated || got.Model != "o4-mini" {
			t.Fatalf("reopened settings = %+v model=%s", got.Settings, got.Model)
		}
	})
}

func TestSessionSettingsEmptyAgentAllowlist(t *testing.T) {
	st := NewMemory()
	t.Cleanup(func() { _ = st.Close() })
	if err := st.CreateSession(t.Context(), protocol.Session{ID: "s", Workspace: "ws"}); err != nil {
		t.Fatal(err)
	}
	settings := protocol.SessionSettings{AgentScopeSet: true, AgentAllowedSet: true, AgentAllowedTools: []string{}}
	if err := st.UpdateSessionSettings(t.Context(), "ws", "s", "p", "m", settings); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetSession(t.Context(), "s")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Settings.AgentAllowedSet || got.Settings.AgentAllowedTools == nil || len(got.Settings.AgentAllowedTools) != 0 {
		t.Fatalf("empty allowlist lost across persistence: %+v", got.Settings)
	}
}
