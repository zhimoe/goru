package plan

import "testing"

func TestBoardUpdate(t *testing.T) {
	b := New()
	var got []Step
	b.SetEmitter(func(steps []Step) { got = steps })
	if _, err := b.Update([]Step{{Step: "one", Status: StatusInProgress}, {Step: "two"}}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[1].Status != StatusPending {
		t.Fatalf("emitted = %#v", got)
	}
	got[0].Step = "mutated"
	if b.Steps()[0].Step != "one" {
		t.Fatal("emitter should receive a copy")
	}
	if _, err := b.Update([]Step{{Step: "bad", Status: "nope"}}); err == nil {
		t.Fatal("expected status error")
	}
	if _, err := b.Update(nil); err == nil {
		t.Fatal("expected empty plan error")
	}
}

func TestTrimPreservesNonbreakingSpace(t *testing.T) {
	b := New()
	if _, err := b.Update([]Step{{Step: " \t\u00a0x\u00a0\r\n"}}); err != nil {
		t.Fatal(err)
	}
	if got := b.Steps()[0].Step; got != "\u00a0x\u00a0" {
		t.Fatalf("%q", got)
	}
}

func TestConcurrentUpdatesReturnOwnSnapshotInNotificationOrder(t *testing.T) {
	b := New()
	entered := make(chan struct{})
	release := make(chan struct{})
	notifications := make(chan string, 2)
	b.SetEmitter(func(steps []Step) {
		if steps[0].Step == "first" {
			close(entered)
			<-release
		}
		notifications <- steps[0].Step
	})
	update := func(step string) <-chan []Step {
		done := make(chan []Step, 1)
		go func() {
			snapshot, err := b.Update([]Step{{Step: step}})
			if err != nil {
				t.Error(err)
			}
			done <- snapshot
		}()
		return done
	}
	first := update("first")
	<-entered
	second := update("second")
	close(release)
	for _, call := range []struct {
		want string
		done <-chan []Step
	}{{"first", first}, {"second", second}} {
		if snapshot := <-call.done; len(snapshot) != 1 || snapshot[0].Step != call.want {
			t.Fatalf("update %s returned %v", call.want, snapshot)
		}
		if got := <-notifications; got != call.want {
			t.Fatalf("notification = %q, want %q", got, call.want)
		}
	}
	if b.Steps()[0].Step != "second" {
		t.Fatal("board did not retain the latest update")
	}
}
