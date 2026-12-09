package headless

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zhimoe/aglet/internal/agent"
	"github.com/zhimoe/aglet/internal/permissions"
	"github.com/zhimoe/aglet/internal/plan"
)

func TestApproverYes(t *testing.T) {
	a := NewApprover(Options{Yes: true, TTY: false})
	d, err := a.Approve(context.Background(), permissions.ApprovalRequest{ToolName: "write_file"})
	if err != nil {
		t.Fatal(err)
	}
	if d != permissions.DecisionAllowOnce {
		t.Fatalf("decision = %v", d)
	}
}

func TestApproverNonTTYDenies(t *testing.T) {
	a := NewApprover(Options{TTY: false})
	_, err := a.Approve(context.Background(), permissions.ApprovalRequest{ToolName: "run_command"})
	if err == nil || !strings.Contains(err.Error(), "not a TTY") {
		t.Fatalf("err = %v", err)
	}
}

func TestApproverDeny(t *testing.T) {
	a := NewApprover(Options{Deny: true, TTY: true})
	_, err := a.Approve(context.Background(), permissions.ApprovalRequest{ToolName: "write_file"})
	if err == nil {
		t.Fatal("expected denial")
	}
}

func TestEventJSONPlan(t *testing.T) {
	b, err := json.Marshal(eventJSON(agent.Event{
		Type: agent.EventPlan,
		Plan: []plan.Step{{Step: "one", Status: plan.StatusInProgress}, {Step: "two", Status: plan.StatusPending}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, `"type":"plan"`) || !strings.Contains(s, `"step":"one"`) || !strings.Contains(s, `"status":"in_progress"`) {
		t.Fatalf("json = %s", s)
	}
}

func TestEventJSONNotice(t *testing.T) {
	b, err := json.Marshal(eventJSON(agent.Event{Type: agent.EventNotice, Text: "hello"}))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, `"type":"notice"`) || !strings.Contains(s, `"text":"hello"`) {
		t.Fatalf("json = %s", s)
	}
}

func TestApproverTTYPrompt(t *testing.T) {
	a := NewApprover(Options{
		TTY: true,
		In:  strings.NewReader("a\n"),
		Err: &strings.Builder{},
	})
	d, err := a.Approve(context.Background(), permissions.ApprovalRequest{ToolName: "write_file"})
	if err != nil {
		t.Fatal(err)
	}
	if d != permissions.DecisionAllowSession {
		t.Fatalf("decision = %v", d)
	}
}

func TestApproverBlockedInputCancels(t *testing.T) {
	in, writer := io.Pipe()
	t.Cleanup(func() { _ = writer.Close(); _ = in.Close() })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{})
	a := NewApprover(Options{TTY: true, In: approvalReader{in, sync.OnceFunc(func() { close(started) })}, Err: io.Discard})
	result := make(chan error, 1)
	go func() {
		_, err := a.Approve(ctx, permissions.ApprovalRequest{ToolName: "edit_file"})
		result <- err
	}()
	<-started
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Approve() = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Approve did not return on cancellation")
	}
}

type approvalReader struct {
	io.Reader
	start func()
}

func (r approvalReader) Read(p []byte) (int, error) {
	r.start()
	return r.Reader.Read(p)
}

type failingOutput struct{ remaining int }

func (w *failingOutput) Write(p []byte) (int, error) {
	if w.remaining == 0 {
		return 0, io.ErrClosedPipe
	}
	w.remaining--
	return len(p), nil
}
func TestOutputFailureCancels(t *testing.T) {
	for _, n := range []int{0, 2} {
		ctx, cancel := context.WithCancelCause(t.Context())
		state := runOutput{cancel: cancel}
		w := state.writer(&failingOutput{remaining: n})
		for range n + 1 {
			_, _ = w.Write([]byte("event"))
		}
		if !errors.Is(context.Cause(ctx), io.ErrClosedPipe) {
			t.Fatal(context.Cause(ctx))
		}
		cancel(nil)
	}
}
