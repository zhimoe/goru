package cli

import (
	"strings"
	"testing"
)

func TestParseHeadlessArgs(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantPrint  bool
		wantPrompt string
		wantFormat string
		wantErr    string
	}{
		{name: "short print", args: []string{"-p", "hello"}, wantPrint: true, wantPrompt: "hello", wantFormat: "text"},
		{name: "long print", args: []string{"--print", "hello"}, wantPrint: true, wantPrompt: "hello", wantFormat: "text"},
		{name: "single dash long", args: []string{"-print", "hello"}, wantPrint: true, wantPrompt: "hello", wantFormat: "text"},
		{name: "flags after prompt", args: []string{"-p", "hello", "--output-format", "json"}, wantPrint: true, wantPrompt: "hello", wantFormat: "json"},
		{name: "flags before prompt", args: []string{"--output-format", "json", "-p", "hello"}, wantPrint: true, wantPrompt: "hello", wantFormat: "json"},
		{name: "inline value", args: []string{"--print", "hello", "--output-format=stream-json"}, wantPrint: true, wantPrompt: "hello", wantFormat: "stream-json"},
		{name: "multiword positional", args: []string{"-p", "hello", "world"}, wantPrint: true, wantPrompt: "hello world", wantFormat: "text"},
		{name: "double dash", args: []string{"-p", "--", "-p"}, wantPrint: true, wantPrompt: "-p", wantFormat: "text"},
		{name: "no prompt", args: []string{"-p"}, wantPrint: true, wantFormat: "text"},
		{name: "prompt after double dash", args: []string{"--", "-p", "hello"}, wantPrompt: "-p hello", wantFormat: "text"},
		{name: "common flags", args: []string{"-p", "hello", "--workspace", "/tmp", "--no-mcp", "--approval", "plan"}, wantPrint: true, wantPrompt: "hello", wantFormat: "text"},
		{name: "json alias", args: []string{"--json", "-p", "hello"}, wantPrint: true, wantPrompt: "hello", wantFormat: "text"},
		{name: "images", args: []string{"-p", "hello", "--image", "a.png", "--image", "b.jpg"}, wantPrint: true, wantPrompt: "hello", wantFormat: "text"},
		{name: "old prompt flag", args: []string{"--prompt", "hello"}, wantErr: "not supported"},
		{name: "old single dash prompt flag", args: []string{"-prompt", "hello"}, wantErr: "not supported"},
		{name: "print with value", args: []string{"-p=hello"}, wantErr: "does not take a value"},
		{name: "long print with value", args: []string{"--print=hello"}, wantErr: "does not take a value"},
		{name: "unknown flag", args: []string{"-p", "hello", "--wat"}, wantErr: "unknown flag"},
		{name: "missing value", args: []string{"-p", "hello", "--output-format"}, wantErr: "requires a value"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseHeadlessArgs(tt.args)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want substring %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Print != tt.wantPrint {
				t.Fatalf("Print = %v, want %v", got.Print, tt.wantPrint)
			}
			if prompt := strings.Join(got.Positional, " "); prompt != tt.wantPrompt {
				t.Fatalf("prompt = %q, want %q", prompt, tt.wantPrompt)
			}
			if got.OutputFormat != tt.wantFormat {
				t.Fatalf("OutputFormat = %q, want %q", got.OutputFormat, tt.wantFormat)
			}
			if tt.name == "json alias" && !got.JSON {
				t.Fatal("JSON alias not parsed")
			}
			if tt.name == "images" && len(got.Images) != 2 {
				t.Fatalf("Images = %v", got.Images)
			}
		})
	}
}

func TestHeadlessRejectsRemovedPromptFlags(t *testing.T) {
	for _, args := range [][]string{
		{"--prompt", "hello"},
		{"-prompt", "hello"},
		{"-p=hello"},
		{"--print=hello"},
	} {
		var out, fail strings.Builder
		rc := Run(args, strings.NewReader(""), &out, &fail)
		if rc != 2 {
			t.Fatalf("%v: rc = %d, want 2 (stderr=%s)", args, rc, fail.String())
		}
		if !strings.Contains(fail.String(), "error:") {
			t.Fatalf("%v: expected clear error, got %q", args, fail.String())
		}
	}
}

func TestHeadlessInputBoundaries(t *testing.T) {
	var out, fail strings.Builder
	if rc := Run([]string{"run", "--help", "-p"}, strings.NewReader(""), &out, &fail); rc != 0 || !strings.Contains(out.String(), "Usage:") {
		t.Fatalf("help: %d %s", rc, fail.String())
	}
	if rc := Run([]string{"-p"}, strings.NewReader(strings.Repeat("x", (2<<20)+1)), &out, &fail); rc != 2 || !strings.Contains(fail.String(), "2 MiB") {
		t.Fatalf("oversize: %d %s", rc, fail.String())
	}
}

func TestTopLevelHelp(t *testing.T) {
	var out, fail strings.Builder
	if rc := Run([]string{"--help"}, strings.NewReader(""), &out, &fail); rc != 0 || fail.Len() != 0 {
		t.Fatalf("%d: %s", rc, fail.String())
	}
	for _, part := range []string{"Examples:", "--workspace", "--config", "--model", "--session", "--sandbox", "--approval", "--no-net", "--no-session", "--no-mcp", "--trust", "--output-file", "--output-schema", "/help coding", "mote run --help"} {
		if !strings.Contains(out.String(), part) {
			t.Errorf("missing %q", part)
		}
	}
}
