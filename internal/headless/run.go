package headless

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"google.golang.org/genai"

	"github.com/zhimoe/aglet/internal/agent"
	"github.com/zhimoe/aglet/internal/permissions"
	"github.com/zhimoe/aglet/internal/textutil"
)

type Options struct {
	Out          io.Writer
	Err          io.Writer
	In           io.Reader
	JSON         bool
	ShowThoughts bool
	TTY          bool
	Yes          bool
	Deny         bool
	Stats        bool
	Images       []*genai.Part
}

func (o *Options) normalize() {
	if o.Out == nil {
		o.Out = os.Stdout
	}
	if o.Err == nil {
		o.Err = os.Stderr
	}
	if o.In == nil {
		o.In = os.Stdin
	}
}

// Approver implements permissions.Approver for non-interactive and
// stdin-prompted use.
type Approver struct {
	opts    Options
	rd      *bufio.Reader
	gate    chan struct{}
	pending <-chan approvalLine
}

type approvalLine struct {
	text string
	err  error
}

func NewApprover(opts Options) *Approver {
	opts.normalize()
	return &Approver{opts: opts, rd: bufio.NewReader(opts.In), gate: make(chan struct{}, 1)}
}

func (a *Approver) Approve(ctx context.Context, req permissions.ApprovalRequest) (permissions.Decision, error) {
	if a.opts.Yes {
		return permissions.DecisionAllowOnce, nil
	}
	if a.opts.Deny {
		return permissions.DecisionDeny, fmt.Errorf("denied by --deny")
	}
	if !a.opts.TTY {
		return permissions.DecisionDeny, fmt.Errorf("approval required for %s, but stdin is not a TTY (use --yes to auto-approve or --deny to reject)", req.ToolName)
	}
	if err := ctx.Err(); err != nil {
		return permissions.DecisionDeny, err
	}
	select {
	case a.gate <- struct{}{}:
	case <-ctx.Done():
		return permissions.DecisionDeny, ctx.Err()
	}
	defer func() { <-a.gate }()
	// A canceled approval may still own a read on a blocking input. Discard
	// that answer before presenting another approval to the same input.
	if a.pending != nil {
		select {
		case <-a.pending:
			a.pending = nil
		case <-ctx.Done():
			return permissions.DecisionDeny, ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		return permissions.DecisionDeny, err
	}
	fmt.Fprintf(a.opts.Err, "\n[approval] %s", req.ToolName)
	if req.Server != "" {
		fmt.Fprintf(a.opts.Err, " (%s)", req.Server)
	}
	if req.Agent != "" && req.Agent != "aglet" {
		fmt.Fprintf(a.opts.Err, " from %s", req.Agent)
	}
	fmt.Fprintln(a.opts.Err)
	if req.Summary != "" {
		fmt.Fprintf(a.opts.Err, "  %s\n", req.Summary)
	}
	if len(req.Args) > 0 {
		if b, err := json.MarshalIndent(req.Args, "  ", "  "); err == nil {
			s := textutil.ClipBytes(string(b), 4000, "...")
			fmt.Fprintln(a.opts.Err, "  "+strings.ReplaceAll(s, "\n", "\n  "))
		}
	}
	if req.Diff != "" {
		fmt.Fprintln(a.opts.Err, "  diff:")
		for line := range strings.SplitSeq(strings.TrimRight(req.Diff, "\n"), "\n") {
			fmt.Fprintln(a.opts.Err, "    "+line)
		}
	}
	fmt.Fprint(a.opts.Err, "Allow? [y]es once / [n]o / [a]lways this session: ")
	read := make(chan approvalLine, 1)
	a.pending = read
	go func() {
		line, err := a.rd.ReadString('\n')
		read <- approvalLine{text: line, err: err}
	}()
	var line string
	var err error
	select {
	case answer := <-read:
		a.pending = nil
		line, err = answer.text, answer.err
	case <-ctx.Done():
		return permissions.DecisionDeny, ctx.Err()
	}
	if ctx.Err() != nil {
		return permissions.DecisionDeny, ctx.Err()
	}
	if err != nil && len(line) == 0 {
		return permissions.DecisionDeny, fmt.Errorf("read approval: %w", err)
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return permissions.DecisionAllowOnce, nil
	case "a", "always":
		return permissions.DecisionAllowSession, nil
	default:
		return permissions.DecisionDeny, fmt.Errorf("tool %q rejected by user", req.ToolName)
	}
}

// Run streams normalized events to the configured writers.
func Run(ctx context.Context, rt *agent.Runtime, prompt string, opts Options) error {
	opts.normalize()
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	output := &runOutput{cancel: cancel}
	opts.Out = output.writer(opts.Out)
	opts.Err = output.writer(opts.Err)
	emitJSON := func(w io.Writer, v any) {
		if err := json.NewEncoder(w).Encode(v); err != nil {
			output.fail(err)
		}
	}
	if opts.JSON {
		emitJSON(opts.Out, map[string]any{"type": "session", "session_id": rt.SessionID()})
	} else {
		fmt.Fprintf(opts.Err, "session: %s\n", rt.SessionID())
	}
	if output.err != nil {
		return output.err
	}
	started := time.Now()
	var totals agent.Usage
	wroteText := false
	endedWithNewline := true
	emit := func(ev agent.Event) {
		if ev.Type == agent.EventUsage && ev.Usage != nil {
			totals.Prompt += ev.Usage.Prompt
			totals.Completion += ev.Usage.Completion
			totals.Total += ev.Usage.Total
		}
		if opts.JSON {
			emitJSON(opts.Out, eventJSON(ev))
			return
		}
		switch ev.Type {
		case agent.EventTextDelta:
			fmt.Fprint(opts.Out, ev.Text)
			wroteText = true
			endedWithNewline = strings.HasSuffix(ev.Text, "\n")
		case agent.EventThought:
			if opts.ShowThoughts {
				fmt.Fprintf(opts.Err, "[thought] %s\n", ev.Text)
			}
		case agent.EventToolCall:
			fmt.Fprintf(opts.Err, "[tool] %s %s\n", ev.Call.Name, compactJSON(ev.Call.Args, 1200))
		case agent.EventToolResult:
			status := "ok"
			if ev.Result.IsError {
				status = "error"
			}
			fmt.Fprintf(opts.Err, "[tool:%s] %s\n", status, textutil.ClipBytes(ev.Result.Text, 4000, textutil.Truncation))
		case agent.EventUsage:
			if ev.Usage != nil {
				fmt.Fprintf(opts.Err, "[usage] prompt=%d completion=%d total=%d\n", ev.Usage.Prompt, ev.Usage.Completion, ev.Usage.Total)
			}
		case agent.EventError:
			if ev.Err != nil {
				fmt.Fprintf(opts.Err, "[error] %v\n", ev.Err)
			}
		case agent.EventPlan:
			fmt.Fprintln(opts.Err, "[plan]")
			for i, step := range ev.Plan {
				fmt.Fprintf(opts.Err, "  %d. [%s] %s\n", i+1, step.Status, step.Step)
			}
		case agent.EventNotice:
			fmt.Fprintf(opts.Err, "[notice] %s\n", ev.Text)
		}
	}
	err := rt.RunWithImages(ctx, prompt, opts.Images, emit)
	if wroteText && !endedWithNewline {
		fmt.Fprintln(opts.Out)
	}
	if opts.Stats {
		elapsed := time.Since(started)
		if opts.JSON {
			emitJSON(opts.Out, map[string]any{
				"type": "summary", "duration_ms": elapsed.Milliseconds(),
				"usage": map[string]int32{"prompt": totals.Prompt, "completion": totals.Completion, "total": totals.Total},
			})
		} else {
			fmt.Fprintf(opts.Err, "[summary] elapsed=%s prompt=%d completion=%d total=%d\n",
				elapsed.Round(time.Millisecond), totals.Prompt, totals.Completion, totals.Total)
		}
	}
	if output.err != nil {
		return output.err
	}
	return err
}

func eventJSON(ev agent.Event) map[string]any {
	m := map[string]any{"type": string(ev.Type)}
	if ev.Author != "" {
		m["author"] = ev.Author
	}
	if ev.Text != "" {
		m["text"] = ev.Text
	}
	if ev.Call != nil {
		m["tool_call"] = map[string]any{"id": ev.Call.ID, "name": ev.Call.Name, "args": ev.Call.Args}
	}
	if ev.Result != nil {
		m["tool_result"] = map[string]any{
			"id": ev.Result.ID, "name": ev.Result.Name, "result": ev.Result.Result,
			"is_error": ev.Result.IsError, "text": ev.Result.Text,
		}
	}
	if ev.Usage != nil {
		m["usage"] = map[string]any{
			"prompt": ev.Usage.Prompt, "completion": ev.Usage.Completion, "total": ev.Usage.Total,
		}
	}
	if ev.Err != nil {
		m["error"] = ev.Err.Error()
	}
	if len(ev.Plan) > 0 {
		m["plan"] = ev.Plan
	}
	return m
}

type runOutput struct {
	err    error
	cancel context.CancelCauseFunc
}

func (o *runOutput) fail(err error) {
	if o.err == nil {
		o.err = fmt.Errorf("write run output: %w", err)
		o.cancel(o.err)
	}
}

type outputWriter struct {
	out   io.Writer
	state *runOutput
}

func (o *runOutput) writer(w io.Writer) io.Writer { return outputWriter{w, o} }
func (w outputWriter) Write(p []byte) (int, error) {
	if w.state.err != nil {
		return 0, w.state.err
	}
	n, err := w.out.Write(p)
	if err == nil && n < len(p) {
		err = io.ErrShortWrite
	}
	if err != nil {
		w.state.fail(err)
	}
	return n, err
}

func compactJSON(v any, max int) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return textutil.ClipBytes(string(b), max, textutil.Truncation)
}
