package gateway

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/zhimoe/mote/internal/core/runtime"
	"github.com/zhimoe/mote/internal/protocol"
	"github.com/zhimoe/mote/internal/transport/httpapi"
)

// Replace only the container boundary. Both HTTP APIs and both databases are real.
func realWorkspace(t *testing.T, limit int) (*testGateway, *runtime.Runtime, string, string, string) {
	t.Helper()
	g := newTestGateway(t)
	token, tid, _ := g.register("owner@example.com", "password-owner")
	wid := g.createWorkspace(token, tid, "test", map[string]any{"max_sessions": limit})
	ws, err := g.store.GetWorkspace(t.Context(), wid)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MOTE_CONFIG_DIR", t.TempDir())
	t.Setenv("MOTE_DATA_DIR", t.TempDir())
	rt, err := runtime.New(t.Context(), runtime.Options{Workspace: t.TempDir(), DisableMCP: true, EnableFiles: true})
	if err != nil {
		t.Fatal(err)
	}
	srv := httpapi.NewServer(rt, ws.WorkerToken, false)
	worker := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { worker.Close(); _ = srv.Shutdown(context.Background()); _ = rt.Close() })
	if _, err = g.store.db.Exec("UPDATE workspaces SET worker_url=? WHERE id=?", worker.URL, wid); err != nil {
		t.Fatal(err)
	}
	member := map[string]string{"email": "member@example.com", "password": "password-member", "role": "member"}
	if r := g.do("POST", "/api/tenants/"+tid+"/members", token, member); r.status != 201 {
		t.Fatal(string(r.body))
	}
	delete(member, "role")
	other := g.do("POST", "/api/auth/login", "", member).json(t)["token"].(string)
	g.createSession(token, wid, "original")
	if err = rt.Store.AppendMessage(t.Context(), protocol.Message{ID: "first", SessionID: "original", Role: protocol.RoleUser, Content: "preserved", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	return g, rt, wid, token, other
}

func TestCreateCannotDeleteExistingSession(t *testing.T) {
	g, rt, wid, owner, other := realWorkspace(t, 3)
	path := "/api/workspaces/" + wid + "/sessions"
	for _, token := range []string{other, owner} {
		r := g.do("POST", path, token, map[string]string{"id": "original"})
		if r.status != 409 && r.status != 404 {
			t.Fatalf("duplicate: %d %s", r.status, r.body)
		}
		if msgs, err := rt.Store.ListBranch(t.Context(), "original", ""); err != nil || len(msgs) != 1 || msgs[0].Content != "preserved" {
			t.Fatalf("original lost: %v %v", msgs, err)
		}
	}
	if _, err := rt.EnsureSession(t.Context(), "unmanaged", "private", "", ""); err != nil {
		t.Fatal(err)
	}
	if r := g.do("POST", path, other, map[string]string{"id": "unmanaged"}); r.status != 409 {
		t.Fatalf("adopted existing worker session: %d", r.status)
	}
	if _, err := rt.Store.GetSession(t.Context(), "unmanaged"); err != nil {
		t.Fatal(err)
	}
	results := make(chan int, 2)
	for range 2 {
		go func() { results <- g.do("POST", path, owner, map[string]string{"id": "race"}).status }()
	}
	a, b := <-results, <-results
	if !(a == 201 && b == 409 || a == 409 && b == 201) {
		t.Fatalf("concurrent create: %d %d", a, b)
	}
	if _, err := rt.Store.GetSession(t.Context(), "race"); err != nil {
		t.Fatal(err)
	}
	if _, err := g.store.db.Exec("CREATE TRIGGER fail_create BEFORE INSERT ON sessions WHEN NEW.id='fail' BEGIN SELECT RAISE(ABORT,'forced'); END"); err != nil {
		t.Fatal(err)
	}
	if r := g.do("POST", path, owner, map[string]string{"id": "fail"}); r.status != 500 {
		t.Fatal(r.status)
	}
	if _, err := rt.Store.GetSession(t.Context(), "fail"); err == nil {
		t.Fatal("orphan worker session")
	}
}

func TestForkOwnershipAndQuota(t *testing.T) {
	g, rt, wid, owner, other := realWorkspace(t, 2)
	path := "/api/workspaces/" + wid + "/sessions"
	fork := path + "/original/fork"
	r := g.do("POST", fork, owner, nil)
	if r.status != 201 {
		t.Fatalf("fork %d %s", r.status, r.body)
	}
	id := r.json(t)["id"].(string)
	child := path + "/" + id
	if r := g.do("GET", child+"/messages", owner, nil); r.status != 200 || !strings.Contains(string(r.body), "preserved") {
		t.Fatalf("fork messages %d %s", r.status, r.body)
	}
	if r := g.do("GET", child+"/messages", other, nil); r.status != 404 {
		t.Fatal(r.status)
	}
	if r := g.do("GET", path, owner, nil); !strings.Contains(string(r.body), id) {
		t.Fatal("fork missing from list")
	}
	if r := g.do("POST", fork, owner, nil); r.status != 429 {
		t.Fatal(r.status)
	}
	if all, err := rt.Store.ListSessions(t.Context(), 10); err != nil || len(all) != 2 {
		t.Fatalf("worker sessions %v %v", all, err)
	}
	if r := g.do("DELETE", child, owner, nil); r.status != 204 {
		t.Fatal(r.status)
	}
}
