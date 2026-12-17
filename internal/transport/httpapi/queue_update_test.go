package httpapi

import (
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
	list := call("GET", "/s/queue", "", "", 200)
	if !strings.Contains(list, `"revision":1`) || !strings.Contains(list, queued) {
		t.Fatalf("queue list: %s", list)
	}
	edited := call("PATCH", "/s/queue/"+queued, `{"text":"edited","expected_revision":1}`, "", 200)
	if !strings.Contains(edited, `"text":"edited"`) || !strings.Contains(edited, `"revision":2`) {
		t.Fatalf("patch response: %s", edited)
	}
	call("PATCH", "/s/queue/"+queued, `{"text":"stale","expected_revision":1}`, "", 409)
	list = call("GET", "/s/queue", "", "", 200)
	if !strings.Contains(list, `"text":"edited"`) || !strings.Contains(list, `"revision":2`) {
		t.Fatalf("queue after conflict: %s", list)
	}
	call("DELETE", "/s/queue/"+queued, "", "", 200)
	call("POST", "/s/queue/clear", "", "", 200)
	p.release <- struct{}{}
	// Wait for the first turn to release the session by draining its release.
	time.Sleep(30 * time.Millisecond)

	// Steer while idle starts a turn instead of storing a stranded steer.
	body := call("POST", "/s/prompt", `{"prompt":"start via steer","queue_mode":"steer"}`, "", 202)
	if !strings.Contains(body, `"outcome":"started"`) {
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
