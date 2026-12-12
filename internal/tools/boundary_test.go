package tools

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestToolBoundaries(t *testing.T) {
	s, _ := SpillOutput("", "", "a"+strings.Repeat("中文🙂", 5000))
	if !utf8.ValidString(s) {
		t.Error("invalid UTF-8")
	}
	r := NewRegistry()
	a := &FuncTool{ToolName: "a"}
	r.Register(a)
	if err := r.Register(&FuncTool{ToolName: "a"}); err == nil {
		t.Fatal("missing collision error")
	}
	if got, _ := r.Get("a"); got != a {
		t.Error("overwritten")
	}
	if err := r.ReplaceExtensions(nil, []*FuncTool{{ToolName: "browser_take_screenshot"}}, true); err != nil {
		t.Fatal(err)
	}
	ctx := WithScope(t.Context(), "s", nil)
	if len(r.SearchAndActivate(ctx, "browser screenshot", 1)) != 1 {
		t.Error("multiword search")
	}
	r.SearchAndActivate(ctx, "browser", 1)
	if len(r.SpecsFor(ctx)) != 2 {
		t.Error("activation missing")
	}
	if len(r.Specs()) != 1 {
		t.Error("shared activation")
	}
}

func TestSearchRelevance(t *testing.T) {
	r := NewRegistry()
	catalog := []*FuncTool{
		{ToolName: "a_report", ToolDesc: "General reference for browser screenshot automation, indexing and browsing"},
		{ToolName: "screenshot", ToolDesc: "Take browser screenshot"},
		{ToolName: "blocked_screenshot", ToolDesc: "browser screenshot"},
	}
	if err := r.ReplaceExtensions(nil, catalog, true); err != nil {
		t.Fatal(err)
	}
	ctx := WithScope(t.Context(), "s", []string{"a_report", "screenshot"})
	got := r.SearchAndActivate(ctx, "browser screenshot", 1)
	if len(got) != 1 || got[0].Name != "screenshot" {
		t.Fatal(got)
	}
}
