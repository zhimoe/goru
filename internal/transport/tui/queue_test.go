package tui

import (
	"github.com/zhimoe/goru/internal/protocol"
	"testing"
)

func TestInteractionQueue(t *testing.T) {
	m := &model{}
	for _, id := range []string{"first", "second"} {
		m.Update(approvalPromptMsg{req: protocol.ApprovalRequest{ID: id}})
	}
	if m.pendingApproval.req.ID != "first" {
		t.Fatal("first approval lost")
	}
}
