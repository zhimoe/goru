package httpapi

import (
	"encoding/json/v2"
	"github.com/zhimoe/mote/internal/core/runtime"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestQueueUpdateRevisionAndSteerIdleStart(t *testing.T) {
	p := &heldProvider{started: make(chan struct{}, 4), release: make(chan struct{}, 4)}
	rt := queueRuntime(t, true, p)
	s := NewServer(rt, "secret", true)
	call := queueClient(t, s)
	call("POST", "", `{"id":"s"}`, "", 201)

	// While a turn is active, enqueue a follow-up then edit it with revision guards.
	call("POST", "/s/prompt", `{"prompt":"one"}`, "", 202)
	select {
	case <-p.started:
	case <-time.After(3 * time.Second):
		t.Fatal("turn did not start")
	}
	queued := acceptedID(t, call("POST", "/s/prompt", `{"prompt":"queued","queue_mode":"enqueue"}`, "", 202))
	call("PATCH", "/s/queue/"+queued, `{"text":"invalid","expected_revision":0}`, "", 409)
	list := call("GET", "/s/queue", "", "", 200)
	var state runtime.QueueState
	if err := json.Unmarshal([]byte(list), &state); err != nil || state.Revision != 1 || len(state.FollowUp) != 1 || state.FollowUp[0].ID != queued {
		t.Fatalf("queue list: %s", list)
	}
	edited := call("PATCH", "/s/queue/"+queued, `{"text":"edited","expected_revision":1}`, "", 200)
	var result struct {
		Revision int64 `json:"revision"`
		Item     struct {
			Text string `json:"text"`
		} `json:"item"`
	}
	if err := json.Unmarshal([]byte(edited), &result); err != nil || result.Revision != 2 || result.Item.Text != "edited" {
		t.Fatalf("patch response: %s", edited)
	}
	call("PATCH", "/s/queue/"+queued, `{"text":"stale","expected_revision":1}`, "", 409)
	list = call("GET", "/s/queue", "", "", 200)
	state = runtime.QueueState{}
	if err := json.Unmarshal([]byte(list), &state); err != nil || state.Revision != 2 || len(state.FollowUp) != 1 || state.FollowUp[0].Text != "edited" {
		t.Fatalf("queue after conflict: %s", list)
	}
	call("DELETE", "/s/queue/"+queued, "", "", 200)
	call("POST", "/s/queue/clear", "", "", 200)
	p.release <- struct{}{}
	deadline := time.Now().Add(3 * time.Second)
	for state := s.brokerFor("s").State(); state.Busy; state = s.brokerFor("s").State() {
		if time.Now().After(deadline) {
			t.Fatalf("turn %s still active", state.ActiveTurnID)
		}
		time.Sleep(time.Millisecond)
	}

	// Steer while idle starts a turn instead of storing a stranded steer.
	body := call("POST", "/s/prompt", `{"prompt":"start via steer","queue_mode":"steer"}`, "", 202)
	var response struct {
		Outcome string `json:"outcome"`
	}
	if err := json.Unmarshal([]byte(body), &response); err != nil || response.Outcome != "started" {
		t.Fatalf("steer idle response: %s", body)
	}
	select {
	case <-p.started:
	case <-time.After(3 * time.Second):
		t.Fatal("steer did not start turn")
	}
	call("POST", "/s/cancel", "", "", 200)
	p.release <- struct{}{}
}

func TestConcurrentQueueEdit(t *testing.T) {
	for _, memory := range []bool{true, false} {
		rt := queueRuntime(t, memory, &heldProvider{})
		s := NewServer(rt, "secret", true)
		call := queueClient(t, s)
		call("POST", "", `{"id":"s"}`, "", 201)
		item, err := rt.QueueFollowUp(t.Context(), "s", "original", nil)
		if err != nil {
			t.Fatal(err)
		}
		h := s.Handler()
		start := make(chan struct{})
		codes := make(chan int, 2)
		for _, text := range []string{"one", "two"} {
			go func() {
				req := httptest.NewRequest("PATCH", "/api/v1/sessions/s/queue/"+item.ID, strings.NewReader(`{"text":"`+text+`","expected_revision":1}`))
				req.Header.Set("Authorization", "Bearer secret")
				w := httptest.NewRecorder()
				<-start
				h.ServeHTTP(w, req)
				codes <- w.Code
			}()
		}
		close(start)
		a, b := <-codes, <-codes
		state, err := rt.QueueState(t.Context(), "s")
		if err != nil || state.Revision != 2 || !(a == 200 && b == 409 || a == 409 && b == 200) {
			t.Fatalf("memory=%v got %d %d state=%+v err=%v", memory, a, b, state, err)
		}
	}
}
