package httpapi

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zhimoe/goru/internal/core/runtime"
	"github.com/zhimoe/goru/internal/llm"
	"github.com/zhimoe/goru/internal/protocol"
)

type echoProvider struct{}

func (echoProvider) Name() string { return "mock" }
func (echoProvider) Stream(_ context.Context, _ llm.Request, onDelta func(llm.Delta)) (llm.Response, error) {
	if onDelta != nil {
		onDelta(llm.Delta{Text: "hello from httpapi"})
	}
	return llm.Response{Text: "hello from httpapi", StopReason: "end_turn"}, nil
}

func TestHTTPAPISessionPromptWebUIAndAuth(t *testing.T) {
	rt, err := runtime.New(t.Context(), runtime.Options{
		Workspace:      t.TempDir(),
		InMemoryStore:  true,
		ApprovalMode:   "full-auto",
		DisableMCP:     true,
		CustomProvider: echoProvider{},
	})
	if err != nil {
		t.Fatalf("runtime.New: %v", err)
	}
	defer rt.Close()

	srv := NewServer(rt, "secret-token", true)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	snippet := func(b []byte) string {
		const maxLen = 256
		if len(b) > maxLen {
			return string(b[:maxLen]) + "...(truncated)"
		}
		return string(b)
	}

	// 1. Embedded Web Terminal UI serves HTML at /.
	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("GET / read body: %v", err)
	}
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "GORU // WEB TERMINAL") {
		t.Fatalf("GET / unexpected response: status=%d body=%q", resp.StatusCode, snippet(body))
	}

	// 2. Unauthorized API request rejected.
	resp, err = http.Get(ts.URL + "/api/v1/doctor")
	if err != nil {
		t.Fatalf("GET /api/v1/doctor: %v", err)
	}
	unauthBody, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("GET /api/v1/doctor read body: %v", err)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /api/v1/doctor expected 401 without token, got status=%d body=%q", resp.StatusCode, snippet(unauthBody))
	}

	// 3. Create session & run synchronous prompt with Bearer token.
	doJSON := func(method, path string, payload any) (*http.Response, []byte) {
		var r io.Reader
		if payload != nil {
			b, err := json.Marshal(payload)
			if err != nil {
				t.Fatalf("%s %s marshal payload: %v", method, path, err)
			}
			r = bytes.NewReader(b)
		}
		req, err := http.NewRequestWithContext(t.Context(), method, ts.URL+path, r)
		if err != nil {
			t.Fatalf("%s %s new request: %v", method, path, err)
		}
		req.Header.Set("Authorization", "Bearer secret-token")
		req.Header.Set("Content-Type", "application/json")
		res, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer res.Body.Close()
		out, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatalf("%s %s read body: %v", method, path, err)
		}
		return res, out
	}

	res, out := doJSON(http.MethodPost, "/api/v1/sessions", map[string]any{"title": "biz-agent"})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v1/sessions failed: status=%d body=%q", res.StatusCode, snippet(out))
	}
	var sess map[string]any
	if err := json.Unmarshal(out, &sess); err != nil {
		t.Fatalf("POST /api/v1/sessions decode JSON: %v (body=%q)", err, snippet(out))
	}
	sid, ok := sess["id"].(string)
	if !ok || strings.TrimSpace(sid) == "" {
		t.Fatalf("POST /api/v1/sessions missing string id in response: %q", snippet(out))
	}

	promptPath := "/api/v1/sessions/" + sid + "/prompt"
	res, out = doJSON(http.MethodPost, promptPath, map[string]any{
		"prompt": "hello",
		"wait":   true,
	})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("POST %s failed: status=%d body=%q", promptPath, res.StatusCode, snippet(out))
	}
	var promptResp struct {
		SessionID string             `json:"session_id"`
		Trace     protocol.TurnTrace `json:"trace"`
	}
	if err := json.Unmarshal(out, &promptResp); err != nil {
		t.Fatalf("POST %s decode response: %v (body=%q)", promptPath, err, snippet(out))
	}
	if promptResp.SessionID != sid || promptResp.Trace.SessionID != sid {
		t.Fatalf("POST %s session_id mismatch: top=%q trace=%q want=%q", promptPath, promptResp.SessionID, promptResp.Trace.SessionID, sid)
	}
	if promptResp.Trace.StopReason != "end_turn" {
		t.Fatalf("POST %s trace.StopReason = %q, want %q (error=%q)", promptPath, promptResp.Trace.StopReason, "end_turn", promptResp.Trace.Error)
	}
	if promptResp.Trace.Error != "" {
		t.Fatalf("POST %s unexpected trace.Error = %q", promptPath, promptResp.Trace.Error)
	}
	if promptResp.Trace.Steps != 1 {
		t.Fatalf("POST %s trace.Steps = %d, want 1", promptPath, promptResp.Trace.Steps)
	}

	// 4. Invalid permission mode rejected with 400 and preserves previous mode.
	res, out = doJSON(http.MethodPost, "/api/v1/mode", map[string]any{"mode": "bogus-mode"})
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("POST /api/v1/mode invalid expected 400, got %d body=%q", res.StatusCode, snippet(out))
	}
	if rt.Policy.Mode() != "full-auto" {
		t.Fatalf("policy mode changed on invalid SetMode: got %q, want full-auto", rt.Policy.Mode())
	}
}

func TestSessionBrokerSlowConsumerRecoveryAndWatermark(t *testing.T) {
	// 1. Slow consumer is explicitly disconnected (channel closed) and can recover terminal EventDone from lastSeq.
	b := newSessionBroker()
	b.maxRing = 16
	b.subBufSize = 2

	ch, _, resync, unsub := b.subscribe(0)
	defer unsub()
	if resync {
		t.Fatalf("unexpected resync on initial subscribe")
	}

	b.publish(protocol.Event{Seq: 1, Type: protocol.EventTextDelta})
	b.publish(protocol.Event{Seq: 2, Type: protocol.EventTextDelta})
	b.publish(protocol.Event{Seq: 3, Type: protocol.EventTextDelta}) // overflows queue size 2 -> closes ch
	b.publish(protocol.Event{Seq: 4, Type: protocol.EventDone})

	var lastReceived int64
	closed := false
	for range 10 {
		ev, ok := <-ch
		if !ok {
			closed = true
			break
		}
		lastReceived = ev.Seq
	}
	if !closed {
		t.Fatalf("expected slow subscriber channel to be closed on overflow")
	}
	if lastReceived != 2 {
		t.Fatalf("expected lastReceived=2 before disconnect, got %d", lastReceived)
	}

	// Reconnect from lastReceived=2 and recover events 3 and 4 (done) without resync.
	_, replay, resync, unsub2 := b.subscribe(lastReceived)
	defer unsub2()
	if resync {
		t.Fatalf("expected no resync when cursor is still within ring")
	}
	if len(replay) != 2 || replay[0].Seq != 3 || replay[1].Seq != 4 || replay[1].Type != protocol.EventDone {
		t.Fatalf("unexpected replay after reconnect: %+v", replay)
	}

	// 2. Interleaved global sequence numbers across two sessions must NOT trigger spurious resync.
	ba := newSessionBroker()
	ba.maxRing = 4
	ba.publish(protocol.Event{Seq: 10, SessionID: "A", Type: protocol.EventTextDelta})
	// Suppose session B consumed seqs 11..99 globally.
	ba.publish(protocol.Event{Seq: 100, SessionID: "A", Type: protocol.EventDone})
	_, replayA, resyncA, unsubA := ba.subscribe(10)
	defer unsubA()
	if resyncA {
		t.Fatalf("interleaved global sequence gap caused spurious resync")
	}
	if len(replayA) != 1 || replayA[0].Seq != 100 {
		t.Fatalf("expected seq 100 replayed, got %+v", replayA)
	}

	// 3. Truly evicted cursor triggers resync.
	ba.publish(protocol.Event{Seq: 101, SessionID: "A"})
	ba.publish(protocol.Event{Seq: 102, SessionID: "A"})
	ba.publish(protocol.Event{Seq: 103, SessionID: "A"})
	ba.publish(protocol.Event{Seq: 104, SessionID: "A"}) // evicts 10 and 100 (evictedSeq=100)
	_, _, resyncExpired, unsubExp := ba.subscribe(10)
	defer unsubExp()
	if !resyncExpired {
		t.Fatalf("expected resync=true for evicted cursor 10 (evictedSeq=%d)", ba.evictedSeq)
	}
}
