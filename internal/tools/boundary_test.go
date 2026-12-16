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

func TestSearchMultiToolQuery(t *testing.T) {
	r := NewRegistry()
	catalog := []*FuncTool{
		{ToolName: "web_fetch", ToolDesc: "Fetch an HTTP/HTTPS web page"},
		{ToolName: "web_search", ToolDesc: "Search the web using a provider"},
		{ToolName: "git_log", ToolDesc: "Show recent git commits"},
	}
	if err := r.ReplaceExtensions(nil, catalog, true); err != nil {
		t.Fatal(err)
	}
	ctx := WithScope(t.Context(), "s", nil)
	got := r.SearchAndActivate(ctx, "web_fetch web_search", 10)
	if len(got) != 2 {
		t.Fatalf("expected 2 matches for multi-tool query, got %d: %+v", len(got), got)
	}
	if got[0].Name != "web_fetch" || got[1].Name != "web_search" {
		t.Fatalf("unexpected matches: %+v", got)
	}
	if empty := r.SearchAndActivate(ctx, "   ", 10); len(empty) != 0 {
		t.Fatalf("whitespace query should return 0 matches, got %+v", empty)
	}
}
