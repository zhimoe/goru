package tools

import (
	"context"
	"errors"
	"github.com/zhimoe/aglet/internal/testproc"
	"strings"
	"testing"
	"time"
)

func newTestJobs(t *testing.T) *JobManager {
	t.Helper()

	m := NewJobManager()
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func TestJobEchoAndCursor(t *testing.T) {
	m := newTestJobs(t)
	snap, err := m.Start(t.TempDir(), testproc.Command(t, "chunks", ""), 0)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Status != JobRunning || snap.ID == "" {
		t.Fatalf("snap = %#v", snap)
	}
	var output strings.Builder
	snap, err = m.Read(t.Context(), snap.ID, 5*time.Second, 0)
	if err != nil {
		t.Fatal(err)
	}
	output.WriteString(snap.Output)
	if snap.Status != JobExited || snap.ExitCode != 0 {
		t.Fatalf("snap = %#v", snap)
	}
	snap, err = m.Read(t.Context(), snap.ID, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	output.WriteString(snap.Output)
	if got := output.String(); got != "ab" {
		t.Fatalf("output = %q", got)
	}
}

func TestJobKill(t *testing.T) {
	m := newTestJobs(t)
	snap, err := m.Start(t.TempDir(), testproc.Command(t, "wait", ""), 0)
	if err != nil {
		t.Fatal(err)
	}
	snap, err = m.Kill(snap.ID)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Status != JobKilled {
		t.Fatalf("status = %q", snap.Status)
	}
}

func TestJobTimeout(t *testing.T) {
	m := newTestJobs(t)
	snap, err := m.Start(t.TempDir(), testproc.Command(t, "wait", ""), 100*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	snap, err = m.Read(t.Context(), snap.ID, 5*time.Second, 0)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Status != JobTimedOut {
		t.Fatalf("status = %q", snap.Status)
	}
}

func TestJobManagerCloseKills(t *testing.T) {
	m := newTestJobs(t)
	snap, err := m.Start(t.TempDir(), testproc.Command(t, "wait", ""), 0)
	if err != nil {
		t.Fatal(err)
	}
	job, ok := m.Get(snap.ID)
	if !ok {
		t.Fatal("job missing")
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-job.done:
	case <-time.After(5 * time.Second):
		t.Fatal("job did not stop")
	}
	if _, err := m.Start(t.TempDir(), "echo x", 0); err == nil {
		t.Fatal("expected closed manager to reject new jobs")
	}
}

func TestJobOutputTruncation(t *testing.T) {
	m := newTestJobs(t)
	// More output than the read limit: More should be true.
	snap, err := m.Start(t.TempDir(), testproc.Command(t, "large", ""), 0)
	if err != nil {
		t.Fatal(err)
	}
	snap, err = m.Read(t.Context(), snap.ID, 5*time.Second, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Output) != 1024 || !snap.More {
		t.Fatalf("len=%d more=%v status=%s", len(snap.Output), snap.More, snap.Status)
	}
}

func TestJobReadCancelsAndPreservesUTF8(t *testing.T) {
	job := &Job{status: JobRunning, done: make(chan struct{})}
	mgr := NewJobManager()
	mgr.jobs["test"] = job
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := mgr.Read(ctx, "test", time.Hour, 4); !errors.Is(err, context.Canceled) {
		t.Fatalf("Read returned %v after cancellation", err)
	}
	_, _ = job.Write([]byte("a你"))
	_, _ = job.Write([]byte("好"))
	got, err := mgr.Read(t.Context(), "test", 0, 5)
	if err != nil || got.Output != "a你" || !got.More {
		t.Fatalf("first read = %#v, %v", got, err)
	}
	got, err = mgr.Read(t.Context(), "test", 0, 5)
	if err != nil || got.Output != "好" || got.More {
		t.Fatalf("second read = %#v, %v", got, err)
	}
}

func TestFixtureProcess(t *testing.T) { testproc.Run() }

func TestJobWaitReportsUnfinishedJob(t *testing.T) {
	job := &Job{ID: "stuck", done: make(chan struct{})}
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if err := waitForJobExit(ctx, job); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), job.ID) {
		t.Fatalf("wait error = %v", err)
	}
	close(job.done)
	if err := waitForJobExit(ctx, job); err != nil {
		t.Fatalf("completed job returned %v", err)
	}
}
