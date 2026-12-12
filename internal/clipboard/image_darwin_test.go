//go:build darwin

package clipboard

import "testing"

func TestAppleScriptString(t *testing.T) {
	got := appleScriptString(`/tmp/a"b\c.png`)
	want := `/tmp/a\"b\\c.png`
	if got != want {
		t.Fatalf("appleScriptString = %q, want %q", got, want)
	}
}
