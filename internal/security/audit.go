package security

import (
	"context"
	"time"
	"uuid"

	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/store"
)

// Auditor records append-only security audit events into Store with automatic secret redaction.
type Auditor struct {
	Store       store.Store
	Redactor    *Redactor
	SandboxMode string
	OnEvent     func(protocol.AuditEvent)
}

func (a *Auditor) Record(ctx context.Context, evt protocol.AuditEvent) {
	if a == nil {
		return
	}
	if evt.ID == "" {
		evt.ID = uuid.New().String()
	}
	if evt.Timestamp.IsZero() {
		evt.Timestamp = time.Now().UTC()
	}
	if evt.SandboxMode == "" {
		evt.SandboxMode = a.SandboxMode
	}
	if a.Redactor != nil {
		evt.Target, _ = a.Redactor.RedactString(evt.Target)
		evt.Details = a.Redactor.RedactMap(evt.Details)
	}
	if a.Store != nil {
		_ = a.Store.AppendAudit(ctx, evt)
	}
	if a.OnEvent != nil {
		a.OnEvent(evt)
	}
}
