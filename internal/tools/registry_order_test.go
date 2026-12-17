package tools

import (
	"context"
	"testing"
)

func TestSpecsForStablePrefixAndSuffixOrder(t *testing.T) {
	r := NewRegistry()
	r.MustRegister(&FuncTool{ToolName: "z_builtin"})
	r.MustRegister(&FuncTool{ToolName: "a_builtin"})
	if err := r.ReplaceExtensions(nil, []*FuncTool{{ToolName: "ext_tool"}}, false); err != nil {
		t.Fatal(err)
	}
	if err := r.ReplaceExtensions(nil, []*FuncTool{{ToolName: "deferred_tool"}}, true); err != nil {
		t.Fatal(err)
	}
	ctx := WithScope(t.Context(), "s", nil)
	before := r.SpecsFor(ctx)
	got := make([]string, 0, len(before))
	for _, s := range before {
		got = append(got, s.Name)
	}
	want := []string{"a_builtin", "z_builtin", "ext_tool"}
	if len(got) != len(want) {
		t.Fatalf("specs = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("specs = %v, want %v", got, want)
		}
	}
	stableBefore := r.StableSpecsFor(ctx)
	if len(stableBefore) != 3 || r.BuiltinSpecCount() != 2 {
		t.Fatalf("stable specs=%d builtins=%d", len(stableBefore), r.BuiltinSpecCount())
	}
	// Activating a deferred tool appends to the suffix without reshuffling the prefix.
	r.Activate(ctx, "deferred_tool")
	after := r.SpecsFor(ctx)
	got = got[:0]
	for _, s := range after {
		got = append(got, s.Name)
	}
	want = []string{"a_builtin", "z_builtin", "ext_tool", "deferred_tool"}
	if len(got) != len(want) {
		t.Fatalf("activated specs = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("activated specs = %v, want %v", got, want)
		}
	}
	stableAfter := r.StableSpecsFor(ctx)
	if len(stableAfter) != len(stableBefore) {
		t.Fatalf("stable prefix changed after activation: %d vs %d", len(stableAfter), len(stableBefore))
	}
	// SQL-like deterministic behavior is exercised through a fresh context too.
	other := WithScope(context.Background(), "other", nil)
	if specs := r.SpecsFor(other); len(specs) != 3 {
		t.Fatalf("activation leaked across scopes: %d", len(specs))
	}
}
