package security

import (
	"context"
	"fmt"
	"time"
	"uuid"

	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/store"
)

const auditPersistTimeout = 5 * time.Second

// Auditor records append-only security audit events into Store with automatic secret redaction.
type Auditor struct {
	Store       store.Store
	Redactor    *Redactor
	SandboxMode string
	OnEvent     func(protocol.AuditEvent)
	OnError     func(protocol.AuditEvent, error)
}

func (a *Auditor) Record(ctx context.Context, evt protocol.AuditEvent) error {
	if a == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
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
		persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), auditPersistTimeout)
		defer cancel()
		if err := a.Store.AppendAudit(persistCtx, evt); err != nil {
			msg := err.Error()
			if a.Redactor != nil {
				msg, _ = a.Redactor.RedactString(msg)
			}
			redactedErr := fmt.Errorf("append audit (session=%s turn=%s action=%s): %s", evt.SessionID, evt.TurnID, evt.Action, msg)
			if a.OnError != nil {
				a.OnError(evt, redactedErr)
			}
			return redactedErr
		}
	}
	if a.OnEvent != nil {
		a.OnEvent(evt)
	}
	return nil
}
