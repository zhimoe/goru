package store

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhimoe/mote/internal/protocol"
)

func seedLargeSearchSession(tb testing.TB, count, bodyBytes int) *SQLiteStore {
	tb.Helper()
	ws := tb.TempDir()
	st, err := NewWorkspaceSQLite(filepath.Join(tb.TempDir(), "large.db"), ws)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	now := time.Now().UTC()
	if err := st.CreateSession(ctx, protocol.Session{ID: "large", Workspace: ws, CreatedAt: now, UpdatedAt: now}); err != nil {
		tb.Fatal(err)
	}
	unit := "filler transcript text for search performance; "
	filler := strings.Repeat(unit, bodyBytes/len(unit)+1)[:bodyBytes]
	parent := ""
	for i := 0; i < count; i++ {
		msg := protocol.Message{
			ID:        fmt.Sprintf("m%05d", i),
			ParentID:  parent,
			SessionID: "large",
			Role:      protocol.RoleAssistant,
			Content:   filler,
			CreatedAt: now.Add(time.Duration(i) * time.Second),
		}
		if i%4 == 0 {
			msg.Role = protocol.RoleTool
			msg.Content = ""
			msg.ToolRes = &protocol.ToolResult{ToolCallID: fmt.Sprintf("c%d", i), Name: "read_file", Content: filler}
		}
		if i == count/2 {
			msg.Content += " zzuniqueneedle zzshorttoken"
		}
		if err := st.AppendMessage(ctx, msg); err != nil {
			tb.Fatalf("append %d: %v", i, err)
		}
		parent = msg.ID
	}
	return st
}

func TestSearchBranchLargeSession(t *testing.T) {
	if testing.Short() {
		t.Skip("large session seed skipped in short mode")
	}
	st := seedLargeSearchSession(t, 1500, 1024)
	ctx := context.Background()
	start := time.Now()
	got, err := st.SearchBranch(ctx, "large", "", "zzuniqueneedle", 50)
	elapsed := time.Since(start)
	if err != nil || len(got) != 1 || got[0].ID != "m00750" {
		t.Fatalf("rare term hits = %+v, %v", got, err)
	}
	got, err = st.SearchBranch(ctx, "large", "", "zz", 50)
	if err != nil || len(got) != 1 || got[0].ID != "m00750" {
		t.Fatalf("short term hits = %+v, %v", got, err)
	}
	got, err = st.SearchBranch(ctx, "large", "", "filler transcript", 10)
	if err != nil || len(got) != 10 || got[0].ID != "m01499" || got[9].ID != "m01490" {
		t.Fatalf("common term hits = %s, err=%v", firstHitIDs(got), err)
	}
	t.Logf("1500-message (~1.5 MiB) branch search: rare term %s", elapsed)
}

func firstHitIDs(msgs []protocol.Message) string {
	ids := make([]string, len(msgs))
	for i, m := range msgs {
		ids[i] = m.ID
	}
	return strings.Join(ids, ",")
}

func BenchmarkSearchBranchLargeSession(b *testing.B) {
	st := seedLargeSearchSession(b, 2000, 2048)
	ctx := context.Background()
	b.ResetTimer()
	for b.Loop() {
		hits, err := st.SearchBranch(ctx, "large", "", "zzuniqueneedle", 50)
		if err != nil || len(hits) != 1 {
			b.Fatalf("hits = %d, err=%v", len(hits), err)
		}
	}
}

func BenchmarkSearchBranchLargeSessionShortQuery(b *testing.B) {
	st := seedLargeSearchSession(b, 2000, 2048)
	ctx := context.Background()
	b.ResetTimer()
	for b.Loop() {
		hits, err := st.SearchBranch(ctx, "large", "", "zz", 50)
		if err != nil || len(hits) != 1 {
			b.Fatalf("hits = %d, err=%v", len(hits), err)
		}
	}
}
