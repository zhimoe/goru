package acp

import (
	"bytes"
	"strings"
	"testing"

	"github.com/zhimoe/mote/internal/core/runtime"
)

func TestResumeRestoresPermissionMode(t *testing.T) {
	t.Setenv("MOTE_CONFIG_DIR", t.TempDir())
	rt, err := runtime.New(t.Context(), runtime.Options{Workspace: t.TempDir(), InMemoryStore: true, DisableMCP: true, ApprovalMode: "ask"})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	sess, err := rt.NewSession(t.Context(), "resume")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SetSessionMode(t.Context(), sess.ID, "plan"); err != nil {
		t.Fatal(err)
	}
	rt.Engine.ForgetSession(sess.ID)
	var out bytes.Buffer
	NewServer(rt, nil, &out).handle(t.Context(), rpcFrame{ID: 1, Method: "session/resume", Params: map[string]any{"session_id": sess.ID}})
	if !strings.Contains(out.String(), `"mode":"plan"`) || rt.Policy.SessionMode(sess.ID) != "plan" {
		t.Fatal(out.String())
	}
}
