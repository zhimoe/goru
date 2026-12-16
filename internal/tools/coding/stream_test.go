package coding

import (
	"bytes"
	"strings"
	"sync"
	"testing"

	"github.com/zhimoe/mote/internal/proc"
)

func TestStreamWriterCapsDisplayBudget(t *testing.T) {
	var mu sync.Mutex
	var out strings.Builder
	w := &streamWriter{
		target: proc.NewBoundedBuffer(0), mu: &mu, channel: "stdout",
		left: 64 << 10,
		emit: func(channel, text string) {
			if channel != "stdout" {
				t.Errorf("channel = %q", channel)
			}
			out.WriteString(text)
		},
	}
	payload := bytes.Repeat([]byte("a"), 100<<10)
	for range 3 {
		if n, err := w.Write(payload); err != nil || n != len(payload) {
			t.Fatalf("Write = %d, %v", n, err)
		}
	}
	w.flush(true)
	if got := out.Len(); got != 64<<10 {
		t.Fatalf("emitted %d bytes, want 64 KiB cap", got)
	}
	if w.target.Len() == 0 {
		t.Fatal("display budget stopped draining command output")
	}
}
