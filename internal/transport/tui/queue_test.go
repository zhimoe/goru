package tui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/zhimoe/goru/internal/protocol"
	"testing"
)

func TestInteractionQueue(t *testing.T) {
	m := &model{}
	replies := make(chan protocol.ApprovalDecision, 2)
	for _, id := range []string{"first", "second"} {
		m.Update(approvalPromptMsg{reply: replies, req: protocol.ApprovalRequest{ID: id}})
	}
	if m.pendingApproval.req.ID != "first" {
		t.Fatal("first approval lost")
	}
	m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	if m.pendingApproval == nil || m.pendingApproval.req.ID != "second" {
		t.Fatal("second approval lost")
	}
	m.Update(tea.KeyPressMsg{Code: 'n', Text: "n"})
	if len(replies) != 2 || !(<-replies).Approved || (<-replies).Approved || m.pendingApproval != nil {
		t.Fatal("incorrect decision order")
	}
	m.Update(eventMsg{Type: protocol.EventTextDelta, Payload: protocol.TextPayload("fixture")})
	if m.streamBuf.String() != "fixture" {
		t.Fatal("missing delta")
	}
}
