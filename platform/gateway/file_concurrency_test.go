package gateway

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"
)

func parallelRequests(n int, fn func(int) apiReply) []apiReply {
	replies := make([]apiReply, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range replies {
		wg.Go(func() { <-start; replies[i] = fn(i) })
	}
	close(start)
	wg.Wait()
	return replies
}

func TestConcurrentUploads(t *testing.T) {
	g := newTestGateway(t)
	token, tenant, _ := g.register("files@example.com", "password-files")
	wid := g.createWorkspace(token, tenant, "quota", map[string]any{"max_storage_bytes": 100, "max_upload_bytes": 60})
	g.createSession(token, wid, "s1")
	g.createSession(token, wid, "s2")
	base := "/api/workspaces/" + wid + "/sessions/"
	payload := bytes.Repeat([]byte("x"), 60)
	replies := parallelRequests(8, func(i int) apiReply {
		return g.do("POST", base+[]string{"s1", "s2"}[i%2]+"/uploads/init", token, map[string]any{"size": 60, "sha256": hashBytes(payload), "name": "file.txt"})
	})
	var id, url, sid string
	for i, r := range replies {
		if r.status == 413 {
			continue
		}
		if r.status != 201 || id != "" {
			t.Fatalf("duplicate or failed reservation %d %s", r.status, r.body)
		}
		id = r.json(t)["id"].(string)
		url = r.json(t)["upload_url"].(string)
		sid = []string{"s1", "s2"}[i%2]
	}
	if id == "" {
		t.Fatal("no reservation")
	}
	puts := parallelRequests(6, func(int) apiReply { return g.do("PUT", url, "", payload) })
	successes := 0
	for _, r := range puts {
		switch r.status {
		case 200:
			successes++
		case 409:
		default:
			t.Fatalf("PUT %d", r.status)
		}
	}
	if successes != 1 {
		t.Fatal(successes)
	}
	completed := parallelRequests(6, func(int) apiReply { return g.do("POST", base+sid+"/uploads/"+id+"/complete", token, nil) })
	for _, r := range completed {
		if r.status != 201 && r.status != 200 || !bytes.Equal(r.body, completed[0].body) {
			t.Fatalf("complete %d %s", r.status, r.body)
		}
	}
	worker := g.runner.worker(wid)
	worker.mu.Lock()
	defer worker.mu.Unlock()
	if len(worker.artifacts[sid]) != 1 {
		t.Fatal("duplicate worker upload")
	}
}

type unavailableDeletes struct{ ObjectStore }

func (unavailableDeletes) Delete(context.Context, string) error { return errors.New("offline") }

func TestDeleteRetriesObjectCleanup(t *testing.T) {
	g := newTestGateway(t)
	token, tenant, _ := g.register("cleanup@example.com", "password-files")
	wid := g.createWorkspace(token, tenant, "cleanup", nil)
	g.createSession(token, wid, "s1")
	path := "/api/workspaces/" + wid + "/sessions/s1"
	if r := g.do("POST", path+"/uploads?name=a.txt", token, []byte("x")); r.status != 201 {
		t.Fatal(r.status)
	}
	original := g.server.objects
	g.server.objects = unavailableDeletes{original}
	if r := g.do("DELETE", path, token, nil); r.status < 500 {
		t.Fatalf("false success %d", r.status)
	}
	if r := g.do("GET", path+"/messages", token, nil); r.status != 409 {
		t.Fatalf("cleanup pending access %d", r.status)
	}
	g.server.objects = original
	if r := g.do("DELETE", path, token, nil); r.status != 204 {
		t.Fatal(r.status)
	}
	if n, err := g.store.SumFileBytes(t.Context(), wid); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}
