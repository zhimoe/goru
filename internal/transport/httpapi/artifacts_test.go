package httpapi

import (
	"context"
	"encoding/json/v2"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhimoe/goru/internal/core/runtime"
	"github.com/zhimoe/goru/internal/llm"
	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/workspace"
)

type publisher struct{ called bool }

func (*publisher) Name() string { return "publisher" }
func (p *publisher) Stream(_ context.Context, _ llm.Request, _ func(llm.Delta)) (llm.Response, error) {
	if p.called {
		return llm.Response{Text: "done", StopReason: "end_turn"}, nil
	}
	p.called = true
	return llm.Response{ToolCalls: []protocol.ToolCall{{ID: "publish", Name: "publish_artifact", Arguments: map[string]any{"path": "out.txt"}}}}, nil
}

func TestArtifactLifecycle(t *testing.T) {
	for _, backend := range []string{"sqlite", "memory", "read-only"} {
		t.Run(backend, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("GORU_CONFIG_DIR", home)
			t.Setenv("GORU_DATA_DIR", home)
			dir := t.TempDir()
			mode := "auto-edit"
			if backend == "read-only" {
				mode = backend
			}
			rt, err := runtime.New(t.Context(), runtime.Options{Workspace: dir, InMemoryStore: backend != "sqlite", EnableFiles: true, DisableMCP: true, ApprovalMode: mode, CustomProvider: &publisher{}})
			if err != nil {
				t.Fatal(err)
			}
			defer rt.Close()
			handler := NewServer(rt, "token", true).Handler()
			request := func(path, body string, status int) *httptest.ResponseRecorder {
				t.Helper()
				method := "POST"
				if body == "" {
					method = "GET"
				}
				req := httptest.NewRequest(method, "/api/v1/sessions"+path, strings.NewReader(body))
				if status != 401 {
					req.Header.Set("Authorization", "Bearer token")
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, req)
				if w.Code != status {
					t.Fatalf("%s: %d %s", path, w.Code, w.Body)
				}
				return w
			}
			request("", `{"id":"a"}`, 201)
			request("", `{"id":"b"}`, 201)
			const upload = "/a/uploads?name="
			if mode == "read-only" {
				request(upload+"input.csv", "data", 403)
				return
			}
			request(upload+"input.csv&token=token", "data", 401)
			request(upload+"..%2Fbad", "data", 400)
			request(upload+"big", strings.Repeat("x", workspace.MaxFileBytes+1), 413)
			request(upload+"input.csv", "data", 201)
			if err := os.WriteFile(filepath.Join(dir, "out.txt"), []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			request("/a/prompt", `{"prompt":"publish","wait":true}`, 200)
			var list struct {
				Items []protocol.Artifact `json:"artifacts"`
			}
			if err := json.Unmarshal(request("/a/artifacts", "", 200).Body.Bytes(), &list); err != nil || len(list.Items) != 2 {
				t.Fatalf("items=%v err=%v", list, err)
			}
			for i, item := range list.Items {
				if item.Kind != []string{"input", "output"}[i] {
					t.Fatal(item)
				}
				path := filepath.Join(dir, item.Path)
				want := []string{"data", "original"}[i]
				if b, err := os.ReadFile(path); err != nil || string(b) != want {
					t.Fatal(string(b), err)
				}
				if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
				request("/b/artifacts/"+item.ID, "", 404)
				got := request("/a/artifacts/"+item.ID, "", 200)
				if got.Body.String() != want || !strings.HasPrefix(got.Header().Get("Content-Disposition"), "attachment") {
					t.Fatal(got)
				}
			}
		})
	}
}
