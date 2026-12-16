package coding

import (
	"context"
	"strings"
	"testing"

	"github.com/zhimoe/mote/internal/protocol"
	"github.com/zhimoe/mote/internal/tools"
)

func TestUpdatePlanValidatesAndFormatsChecklist(t *testing.T) {
	reg := tools.NewRegistry()
	var got []protocol.PlanItem
	RegisterGitAndPlan(reg, Options{OnPlanUpdate: func(_ context.Context, items []protocol.PlanItem) {
		got = items
	}})
	tool, ok := reg.Get("update_plan")
	if !ok {
		t.Fatal("update_plan not registered")
	}
	out, err := tool.Execute(t.Context(), map[string]any{"items": []any{
		map[string]any{"title": "  Inspect   auth flow ", "status": "in_progress"},
		map[string]any{"title": "Fix proxy", "status": "done"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Title != "Inspect auth flow" || got[0].Status != "in_progress" || got[1].Status != "completed" {
		t.Fatalf("captured items = %+v", got)
	}
	for _, want := range []string{"1/2 done, 1 in progress", "1. [in_progress] Inspect auth flow", "2. [completed] Fix proxy"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output missing %q:\n%s", want, out)
		}
	}

	if _, err := tool.Execute(t.Context(), map[string]any{"items": []any{map[string]any{"title": " ", "status": "pending"}}}); err == nil || !strings.Contains(err.Error(), "empty title") {
		t.Fatalf("empty title err = %v", err)
	}
	if _, err := tool.Execute(t.Context(), map[string]any{"items": []any{map[string]any{"title": "Do", "status": "running"}}}); err == nil || !strings.Contains(err.Error(), "invalid status") {
		t.Fatalf("invalid status err = %v", err)
	}
	tooMany := make([]any, 13)
	for i := range tooMany {
		tooMany[i] = map[string]any{"title": "Step", "status": "pending"}
	}
	if _, err := tool.Execute(t.Context(), map[string]any{"items": tooMany}); err == nil || !strings.Contains(err.Error(), "at most 12 steps") {
		t.Fatalf("too many err = %v", err)
	}
}
