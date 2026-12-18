package gateway

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestPromptKeyAtQuota(t *testing.T) {
	g := newTestGateway(t)
	token, tenant, _ := g.register("idem@example.com", "password-idem")
	wid := g.createWorkspace(token, tenant, "quota", map[string]any{"max_daily_prompts": 1})
	g.createSession(token, wid, "s")
	send := func(key, prompt string) apiReply {
		req, err := http.NewRequest("POST", g.http.URL+"/api/workspaces/"+wid+"/sessions/s/prompt", strings.NewReader(`{"prompt":"`+prompt+`"}`))
		if err != nil {
			t.Error(err)
			return apiReply{}
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Idempotency-Key", key)
		resp, err := g.client.Do(req)
		if err != nil {
			t.Error(err)
			return apiReply{}
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return apiReply{status: resp.StatusCode, body: body}
	}
	if r := send("key", "fail"); r.status != 500 {
		t.Fatal(r.status)
	}
	for _, r := range parallelRequests(5, func(int) apiReply { return send("key", "same") }) {
		if r.status != 200 {
			t.Fatalf("replay %d %s", r.status, r.body)
		}
	}
	if r := send("key", "changed"); r.status != 409 {
		t.Fatal(r.status)
	}
	if r := send("next", "same"); r.status != 429 {
		t.Fatal(r.status)
	}
	if n, err := g.store.GetDailyPrompts(t.Context(), wid, time.Now().UTC().Format("2006-01-02")); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}
