package proc

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
)

type BoundedBuffer struct {
	mu        sync.Mutex
	maxBytes  int
	tail      bool
	buf       bytes.Buffer
	truncated bool
	total     int64
}

func NewBoundedBuffer(maxBytes int) *BoundedBuffer {
	if maxBytes <= 0 {
		maxBytes = 256 * 1024
	}
	return &BoundedBuffer{maxBytes: maxBytes}
}

// NewTailBuffer retains the latest bytes for long-lived interactive jobs.
func NewTailBuffer(maxBytes int) *BoundedBuffer {
	b := NewBoundedBuffer(maxBytes)
	b.tail = true
	return b
}

func (b *BoundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.total += int64(len(p))
	remain := b.maxBytes - b.buf.Len()
	if b.tail && len(p) > remain {
		b.truncated = true
		b.buf.Next(len(p) - remain)
		_, _ = b.buf.Write(p[max(0, len(p)-b.maxBytes):])
		return len(p), nil
	}
	if remain > 0 {
		if len(p) <= remain {
			_, _ = b.buf.Write(p)
		} else {
			_, _ = b.buf.Write(p[:remain])
			b.truncated = true
		}
	} else if len(p) > 0 {
		b.truncated = true
	}
	return len(p), nil
}

func (b *BoundedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := strings.ToValidUTF8(b.buf.String(), "")
	if b.truncated && b.tail {
		return fmt.Sprintf("[first %d bytes omitted]\n%s", b.total-int64(b.buf.Len()), s)
	}
	if b.truncated {
		return fmt.Sprintf("%s\n[output truncated: %d bytes total, limit %d bytes]", s, b.total, b.maxBytes)
	}
	return s
}

func (b *BoundedBuffer) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Len()
}
