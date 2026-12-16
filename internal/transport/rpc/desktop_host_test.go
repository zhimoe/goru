package rpc_test

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zhimoe/mote/internal/core/runtime"
	"github.com/zhimoe/mote/internal/llm"
	"github.com/zhimoe/mote/internal/protocol"
	"github.com/zhimoe/mote/internal/transport/rpc"
)

type rpcHarness struct {
	t      *testing.T
	send   *io.PipeWriter
	out    *io.PipeReader
	done   chan error
	cancel context.CancelFunc

	mu        sync.Mutex
	nextID    int
	replies   map[int]chan map[string]any
	events    []protocol.Event
	callbacks chan map[string]any
}

func startRPCHarness(t *testing.T, rt *runtime.Runtime) *rpcHarness {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	ctx, cancel := context.WithCancel(t.Context())
	h := &rpcHarness{
		t:         t,
		send:      inW,
		out:       outR,
		done:      make(chan error, 1),
		cancel:    cancel,
		replies:   make(map[int]chan map[string]any),
		callbacks: make(chan map[string]any, 32),
	}
	go func() {
		h.done <- rpc.NewServer(rt, inR, outW).Serve(ctx)
		_ = outW.Close()
	}()
	go func() {
		sc := bufio.NewScanner(outR)
		sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for sc.Scan() {
			var msg map[string]any
			if err := json.Unmarshal(sc.Bytes(), &msg); err != nil {
				continue
			}
			method, _ := msg["method"].(string)
			if method == "event" {
				if params, ok := msg["params"].(map[string]any); ok {
					if rawEv, ok := params["event"]; ok {
						if b, err := json.Marshal(rawEv); err == nil {
							var ev protocol.Event
							if json.Unmarshal(b, &ev) == nil {
								h.mu.Lock()
								h.events = append(h.events, ev)
								h.mu.Unlock()
							}
						}
					}
				}
				continue
			}
			if method != "" && msg["id"] != nil {
				h.callbacks <- msg
				continue
			}
			if idFloat, ok := msg["id"].(float64); ok {
				id := int(idFloat)
				h.mu.Lock()
				ch := h.replies[id]
				delete(h.replies, id)
				h.mu.Unlock()
				if ch != nil {
					ch <- msg
				}
			}
		}
	}()
	t.Cleanup(func() {
		_ = inW.Close()
		cancel()
		select {
		case <-h.done:
		case <-time.After(3 * time.Second):
		}
		_ = outR.Close()
	})
	return h
}

func (h *rpcHarness) call(method string, params map[string]any) map[string]any {
	h.t.Helper()
	h.mu.Lock()
	h.nextID++
	id := h.nextID
	ch := make(chan map[string]any, 1)
	h.replies[id] = ch
	h.mu.Unlock()

	req := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		req["params"] = params
	}
	b, err := json.Marshal(req)
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := fmt.Fprintln(h.send, string(b)); err != nil {
		h.t.Fatal(err)
	}
	select {
	case msg := <-ch:
		return msg
	case <-time.After(5 * time.Second):
		h.t.Fatalf("timeout waiting for RPC reply to %s", method)
		return nil
	}
}

func (h *rpcHarness) callOK(method string, params map[string]any) map[string]any {
	h.t.Helper()
	msg := h.call(method, params)
	if msg["error"] != nil {
		h.t.Fatalf("%s returned error: %+v", method, msg["error"])
	}
	res, _ := msg["result"].(map[string]any)
	return res
}

func (h *rpcHarness) respondCallback(id any, result map[string]any) {
	h.t.Helper()
	b, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := fmt.Fprintln(h.send, string(b)); err != nil {
		h.t.Fatal(err)
	}
}

func (h *rpcHarness) allEvents() []protocol.Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]protocol.Event, len(h.events))
	copy(out, h.events)
	return out
}

type scriptedStep func(llm.Request, func(llm.Delta)) (llm.Response, error)

type scriptedProvider struct {
	mu    sync.Mutex
	steps []scriptedStep
}

func (p *scriptedProvider) Name() string { return "scripted" }

func (p *scriptedProvider) Stream(_ context.Context, req llm.Request, emit func(llm.Delta)) (llm.Response, error) {
	p.mu.Lock()
	if len(p.steps) == 0 {
		p.mu.Unlock()
		emit(llm.Delta{Text: "done"})
		return llm.Response{Text: "done", StopReason: "end_turn"}, nil
	}
	fn := p.steps[0]
	p.steps = p.steps[1:]
	p.mu.Unlock()
	return fn(req, emit)
}

func TestRPCDesktopHostCapabilitiesSessionsDiffRewindAndSearch(t *testing.T) {
	ws := t.TempDir()
	t.Setenv("MOTE_DATA_DIR", t.TempDir())
	t.Setenv("MOTE_CONFIG_DIR", t.TempDir())
	t.Setenv("DEEPSEEK_API_KEY", "sk-secret-do-not-leak-12345")

	prov := &scriptedProvider{steps: []scriptedStep{
		func(_ llm.Request, _ func(llm.Delta)) (llm.Response, error) {
			return llm.Response{
				ToolCalls: []protocol.ToolCall{{
					ID:        "tc-write",
					Name:      "write_file",
					Arguments: map[string]any{"path": "hello.txt", "content": "line1\nline2\n"},
				}},
			}, nil
		},
		func(_ llm.Request, emit func(llm.Delta)) (llm.Response, error) {
			emit(llm.Delta{Text: "Created hello.txt with authentication notes."})
			return llm.Response{Text: "Created hello.txt with authentication notes.", StopReason: "end_turn"}, nil
		},
	}}

	rt, err := runtime.New(t.Context(), runtime.Options{
		Workspace:      ws,
		DisableMCP:     true,
		ApprovalMode:   "auto",
		CustomProvider: prov,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	h := startRPCHarness(t, rt)

	// 1. capabilities & models.list (must never leak API key).
	caps := h.callOK("capabilities", nil)
	if caps["protocol_version"] != float64(runtime.ProtocolVersion) {
		t.Fatalf("unexpected protocol_version: %+v", caps["protocol_version"])
	}
	if strings.Contains(protocol.MarshalJSONString(caps), "sk-secret-do-not-leak") {
		t.Fatal("capabilities leaked secret")
	}
	var rpcCaps runtime.CapabilitiesReport
	if raw, err := json.Marshal(caps); err != nil {
		t.Fatalf("marshal capabilities: %v", err)
	} else if err := json.Unmarshal(raw, &rpcCaps); err != nil {
		t.Fatalf("decode capabilities: %v", err)
	}
	if !slices.Contains(rpcCaps.Features, "audit.stream") {
		t.Fatalf("RPC capabilities must advertise audit.stream: %+v", rpcCaps.Features)
	}
	models := h.callOK("models.list", nil)
	if strings.Contains(protocol.MarshalJSONString(models), "sk-secret-do-not-leak") {
		t.Fatal("models.list leaked secret")
	}
	if provs, _ := models["providers"].([]any); len(provs) == 0 {
		t.Fatalf("expected non-empty providers catalog: %+v", models)
	}

	// 2. session.create + rename + mode + list (>50 check via extra sessions not needed; verify subagent filtering).
	h.callOK("session.create", map[string]any{"session_id": "s1", "title": "Initial"})
	renamed := h.callOK("session.rename", map[string]any{"session_id": "s1", "title": "Renamed Title"})
	if sess, _ := renamed["session"].(map[string]any); sess["title"] != "Renamed Title" {
		t.Fatalf("unexpected renamed session: %+v", renamed)
	}
	modeRes := h.callOK("session.mode", map[string]any{"session_id": "s1", "mode": "auto"})
	if modeRes["mode"] != "auto" {
		t.Fatalf("unexpected mode: %+v", modeRes)
	}

	// 3. turn.run writes hello.txt in non-Git workspace -> check seq events, audit stream, diff, rewind_preview, search, export.
	h.callOK("turn.run", map[string]any{"session_id": "s1", "prompt": "Write hello.txt"})

	// Verify monotonic seq on session events + real-time audit event received.
	evs := h.allEvents()
	var prevSeq int64
	var sawAudit bool
	var seqCount int
	for _, ev := range evs {
		if ev.Type == protocol.EventAudit {
			sawAudit = true
			continue
		}
		if ev.SessionID == "s1" && ev.Seq > 0 {
			if ev.Seq <= prevSeq {
				t.Fatalf("non-monotonic seq: %d <= %d", ev.Seq, prevSeq)
			}
			prevSeq = ev.Seq
			seqCount++
		}
	}
	if seqCount == 0 {
		t.Fatal("expected sequenced session events")
	}
	if !sawAudit {
		t.Fatal("expected real-time audit event over RPC")
	}

	// Verify session.events replay.
	evRes := h.callOK("session.events", map[string]any{"session_id": "s1", "from_seq": prevSeq - 1})
	if resync, _ := evRes["resync_required"].(bool); resync {
		t.Fatalf("unexpected resync_required: %+v", evRes)
	}
	if replayed, _ := evRes["events"].([]any); len(replayed) != 1 {
		t.Fatalf("expected 1 replayed event, got %+v", evRes)
	}

	// Verify session.diff in non-Git workspace!
	diffRes := h.callOK("session.diff", map[string]any{"session_id": "s1"})
	files, _ := diffRes["files"].([]any)
	if len(files) != 1 {
		t.Fatalf("expected 1 file diff, got %+v", diffRes)
	}
	f0, _ := files[0].(map[string]any)
	if f0["status"] != "added" || f0["additions"] != float64(2) || !strings.Contains(fmt.Sprint(f0["patch"]), "+line1") {
		t.Fatalf("unexpected file diff: %+v", f0)
	}

	// Verify session.rewind_preview clean, then detect external conflict without modifying disk.
	hist := h.callOK("session.history", map[string]any{"session_id": "s1"})
	msgs, _ := hist["messages"].([]any)
	firstMsg, _ := msgs[0].(map[string]any)
	firstMsgID, _ := firstMsg["id"].(string)

	prevClean := h.callOK("session.rewind_preview", map[string]any{"session_id": "s1", "message_id": firstMsgID})
	if can, _ := prevClean["can_rewind"].(bool); !can {
		t.Fatalf("expected clean rewind preview, got %+v", prevClean)
	}
	// Mutate file externally -> preview must flag conflict and NOT touch file.
	if err := os.WriteFile(filepath.Join(ws, "hello.txt"), []byte("external edit\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	prevConflict := h.callOK("session.rewind_preview", map[string]any{"session_id": "s1", "message_id": firstMsgID})
	if can, _ := prevConflict["can_rewind"].(bool); can {
		t.Fatalf("expected conflict in rewind preview, got %+v", prevConflict)
	}
	data, _ := os.ReadFile(filepath.Join(ws, "hello.txt"))
	if string(data) != "external edit\n" {
		t.Fatalf("rewind preview must be read-only, file changed to %q", string(data))
	}

	// Verify session.search (FTS5) + session.export + session.usage + extensions endpoints.
	searchRes := h.callOK("session.search", map[string]any{"query": "authentication"})
	if hits, _ := searchRes["hits"].([]any); len(hits) != 1 {
		t.Fatalf("expected 1 search hit, got %+v", searchRes)
	}
	expRes := h.callOK("session.export", map[string]any{"session_id": "s1", "format": "markdown"})
	if !strings.Contains(fmt.Sprint(expRes["content"]), "Renamed Title") {
		t.Fatalf("unexpected export: %+v", expRes)
	}
	h.callOK("session.usage", map[string]any{"session_id": "s1"})
	h.callOK("skills.list", nil)
	h.callOK("mcp.status", nil)
	h.callOK("plugins.list", nil)
	h.callOK("agents.list", map[string]any{"session_id": "s1"})

	// Verify session.delete cleans up.
	h.callOK("session.delete", map[string]any{"session_id": "s1"})
	listAfter := h.callOK("session.list", nil)
	if sessions, _ := listAfter["sessions"].([]any); len(sessions) != 0 {
		t.Fatalf("expected 0 sessions after delete, got %+v", sessions)
	}
}

func TestRPCStructuredAskStateAndFollowUpQueue(t *testing.T) {
	ws := t.TempDir()
	t.Setenv("MOTE_DATA_DIR", t.TempDir())
	t.Setenv("MOTE_CONFIG_DIR", t.TempDir())

	var seenPrompts []string
	var mu sync.Mutex
	prov := &scriptedProvider{steps: []scriptedStep{
		// Turn 1 step 1: invoke multi-select ask_question.
		func(req llm.Request, _ func(llm.Delta)) (llm.Response, error) {
			mu.Lock()
			if len(req.Messages) > 0 {
				seenPrompts = append(seenPrompts, req.Messages[len(req.Messages)-1].Content)
			}
			mu.Unlock()
			return llm.Response{
				ToolCalls: []protocol.ToolCall{{
					ID:   "tc-ask",
					Name: "ask_question",
					Arguments: map[string]any{
						"questions": []any{
							map[string]any{
								"id":       "db",
								"header":   "Database",
								"question": "Pick databases",
								"multiple": true,
								"options":  []any{map[string]any{"label": "PostgreSQL"}, map[string]any{"label": "SQLite"}},
							},
						},
					},
				}},
			}, nil
		},
		// Turn 1 step 2: confirm structured answer received.
		func(req llm.Request, emit func(llm.Delta)) (llm.Response, error) {
			last := req.Messages[len(req.Messages)-1]
			if last.ToolRes == nil || !strings.Contains(last.ToolRes.Content, "PostgreSQL") || !strings.Contains(last.ToolRes.Content, "SQLite") {
				return llm.Response{}, fmt.Errorf("missing structured answers in tool result: %+v", last.ToolRes)
			}
			emit(llm.Delta{Text: "turn1-ok"})
			return llm.Response{Text: "turn1-ok", StopReason: "end_turn"}, nil
		},
		// Turn 2 (auto-triggered from follow-up queue!).
		func(req llm.Request, emit func(llm.Delta)) (llm.Response, error) {
			mu.Lock()
			seenPrompts = append(seenPrompts, req.Messages[len(req.Messages)-1].Content)
			mu.Unlock()
			emit(llm.Delta{Text: "followup-ok"})
			return llm.Response{Text: "followup-ok", StopReason: "end_turn"}, nil
		},
	}}

	rt, err := runtime.New(t.Context(), runtime.Options{
		Workspace:      ws,
		DisableMCP:     true,
		CustomProvider: prov,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	h := startRPCHarness(t, rt)
	h.callOK("session.create", map[string]any{"session_id": "s-ask", "title": "Ask & FollowUp"})

	turnDone := make(chan map[string]any, 1)
	go func() {
		turnDone <- h.callOK("turn.run", map[string]any{"session_id": "s-ask", "prompt": "first prompt"})
	}()

	// Wait for ask.request callback from server.
	var cb map[string]any
	select {
	case cb = <-h.callbacks:
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for ask.request")
	}
	if cb["method"] != "ask.request" {
		t.Fatalf("expected ask.request, got %+v", cb)
	}

	// While blocked on ask, queue a follow-up prompt AND verify session.state reports busy + pending_asks + followup!
	fu := h.callOK("turn.followup", map[string]any{"session_id": "s-ask", "prompt": "queued followup"})
	if fu["ok"] != true {
		t.Fatalf("unexpected followup reply: %+v", fu)
	}
	st := h.callOK("session.state", map[string]any{"session_id": "s-ask"})
	if busy, _ := st["busy"].(bool); !busy {
		t.Fatalf("expected busy=true during ask, got %+v", st)
	}
	if asks, _ := st["pending_asks"].([]any); len(asks) != 1 {
		t.Fatalf("expected 1 pending ask in state, got %+v", st)
	}
	if qCount, _ := st["pending_queue_count"].(float64); qCount != 1 {
		t.Fatalf("expected pending_queue_count=1, got %+v", st)
	}

	// Answer the structured question.
	h.respondCallback(cb["id"], map[string]any{
		"answers": []map[string]any{{
			"id":       "db",
			"selected": []string{"PostgreSQL", "SQLite"},
		}},
	})

	// Wait for turn.run (which also drains the queued follow-up automatically).
	select {
	case <-turnDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for turn.run completion")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(seenPrompts) != 2 || seenPrompts[0] != "first prompt" || seenPrompts[1] != "queued followup" {
		t.Fatalf("expected both initial prompt and queued followup to execute, got %+v", seenPrompts)
	}
}
