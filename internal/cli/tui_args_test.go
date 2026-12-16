package cli

import (
	"strings"
	"testing"
)

func TestParseTUIArgs(t *testing.T) {
	tests := []struct {
		name         string
		args         []string
		wantPrompt   string
		wantSession  string
		wantApproval string
		wantHelp     bool
		wantErr      string
	}{
		{name: "no prompt"},
		{name: "single word prompt", args: []string{"检查当前项目"}, wantPrompt: "检查当前项目"},
		{name: "multi word prompt", args: []string{"check", "this", "repo"}, wantPrompt: "check this repo"},
		{name: "flags before prompt", args: []string{"--model", "m", "--approval", "plan", "检查当前项目"}, wantPrompt: "检查当前项目", wantApproval: "plan"},
		{name: "flags after prompt", args: []string{"检查当前项目", "--session", "s1", "--approval=auto"}, wantPrompt: "检查当前项目", wantSession: "s1", wantApproval: "auto"},
		{name: "double dash subcommand text", args: []string{"--", "doctor"}, wantPrompt: "doctor"},
		{name: "double dash hyphen text", args: []string{"--", "--help"}, wantPrompt: "--help"},
		{name: "double dash stops flag parsing", args: []string{"--", "ask", "--model", "x"}, wantPrompt: "ask --model x"},
		{name: "help", args: []string{"--help"}, wantHelp: true},
		{name: "help with value", args: []string{"--help=1"}, wantErr: "does not take a value"},
		{name: "unknown flag", args: []string{"--wat"}, wantErr: "unknown flag"},
		{name: "missing flag value", args: []string{"--session"}, wantErr: "requires a value"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseTUIArgs(tt.args)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want substring %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Help != tt.wantHelp {
				t.Fatalf("Help = %v, want %v", got.Help, tt.wantHelp)
			}
			if prompt := got.prompt(); prompt != tt.wantPrompt {
				t.Fatalf("prompt = %q, want %q", prompt, tt.wantPrompt)
			}
			if got.SessionID != tt.wantSession {
				t.Fatalf("SessionID = %q, want %q", got.SessionID, tt.wantSession)
			}
			if got.approval != tt.wantApproval {
				t.Fatalf("approval = %q, want %q", got.approval, tt.wantApproval)
			}
		})
	}
}

func TestHeadlessInvocationDetection(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want bool
	}{
		{name: "print flag", args: []string{"-p", "hello"}, want: true},
		{name: "print after common flags", args: []string{"--output-format", "json", "-p", "hello"}, want: true},
		{name: "json alias", args: []string{"--json", "-p", "hello"}, want: true},
		{name: "double dash disables detection", args: []string{"--", "-p", "hello"}, want: false},
		{name: "plain tui flags", args: []string{"--model", "x", "question"}, want: false},
		{name: "double dash json text", args: []string{"--", "--json"}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isHeadlessInvocation(tt.args); got != tt.want {
				t.Fatalf("isHeadlessInvocation(%v) = %v, want %v", tt.args, got, tt.want)
			}
		})
	}
}

func TestTopLevelHelpMentionsPromptStart(t *testing.T) {
	var out, fail strings.Builder
	if rc := Run([]string{"--help"}, strings.NewReader(""), &out, &fail); rc != 0 || fail.Len() != 0 {
		t.Fatalf("rc=%d stderr=%s", rc, fail.String())
	}
	for _, part := range []string{`mote "检查当前项目"`, `mote -- "doctor"`, `mote [options] ["prompt"]`} {
		if !strings.Contains(out.String(), part) {
			t.Errorf("help missing %q", part)
		}
	}
}

func TestTUIHelpAndErrorsDoNotStartRuntime(t *testing.T) {
	var out, fail strings.Builder
	if rc := Run([]string{"tui", "--help"}, strings.NewReader(""), &out, &fail); rc != 0 || !strings.Contains(out.String(), "Options may appear before or after the prompt") {
		t.Fatalf("tui help: rc=%d out=%q err=%q", rc, out.String(), fail.String())
	}

	out.Reset()
	fail.Reset()
	if rc := Run([]string{"--wat"}, strings.NewReader(""), &out, &fail); rc != 2 || !strings.Contains(fail.String(), "unknown flag") {
		t.Fatalf("invalid TUI flag: rc=%d out=%q err=%q", rc, out.String(), fail.String())
	}
}
