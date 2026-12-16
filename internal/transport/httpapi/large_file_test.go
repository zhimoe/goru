package httpapi

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhimoe/mote/internal/core/runtime"
	"github.com/zhimoe/mote/internal/llm"
	"github.com/zhimoe/mote/internal/protocol"
	"github.com/zhimoe/mote/internal/store"
)

type largePublisher struct {
	called bool
	path   string
}

func (*largePublisher) Name() string { return "large-publisher" }
func (p *largePublisher) Stream(_ context.Context, _ llm.Request, _ func(llm.Delta)) (llm.Response, error) {
	if p.called {
		return llm.Response{Text: "done", StopReason: "end_turn"}, nil
	}
	p.called = true
	return llm.Response{ToolCalls: []protocol.ToolCall{{ID: "publish", Name: "publish_artifact", Arguments: map[string]any{"path": p.path}}}}, nil
}

func TestTwentyMiBUploadPublishAndRestartDownload(t *testing.T) {
	const size = 20 << 20
	home, ws := t.TempDir(), t.TempDir()
	t.Setenv("MOTE_CONFIG_DIR", home)
	t.Setenv("MOTE_DATA_DIR", home)
	cfg := `{"files":{"max_upload_bytes":20971520,"max_session_artifacts":8}}`
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	// The same 20 MiB sample is available to the TUI/workspace path directly and
	// to Web clients through upload. Both must produce downloadable snapshots.
	workspaceData := bytes.Repeat([]byte("0123456789abcdef"), size/16)
	uploadData := bytes.Repeat([]byte("fedcba9876543210"), size/16)
	if err := os.WriteFile(filepath.Join(ws, "result.bin"), workspaceData, 0600); err != nil {
		t.Fatal(err)
	}
	open := func() (*runtime.Runtime, *Server) {
		t.Helper()
		rt, err := runtime.New(t.Context(), runtime.Options{
			Workspace: ws, EnableFiles: true, DisableMCP: true, ApprovalMode: "auto",
			CustomProvider: &largePublisher{path: "result.bin"},
		})
		if err != nil {
			t.Fatal(err)
		}
		return rt, NewServer(rt, "secret", true)
	}
	rt, srv := open()
	var uploaded protocol.Artifact
	{
		h := srv.Handler()
		call := func(method, path string, body []byte, status int) *httptest.ResponseRecorder {
			t.Helper()
			var reader *bytes.Reader
			if body != nil {
				reader = bytes.NewReader(body)
			} else {
				reader = bytes.NewReader(nil)
			}
			r := httptest.NewRequest(method, path, reader)
			r.Header.Set("Authorization", "Bearer secret")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != status {
				t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
			}
			return w
		}
		call("POST", "/api/v1/sessions", []byte(`{"id":"a"}`), 201)
		oversized := append(bytes.Clone(uploadData), 'x')
		call("POST", "/api/v1/sessions/a/uploads?name=too-big.csv", oversized, http.StatusRequestEntityTooLarge)
		w := call("POST", "/api/v1/sessions/a/uploads?name=sample.csv", uploadData, 201)
		if err := json.Unmarshal(w.Body.Bytes(), &uploaded); err != nil || uploaded.Size != size || uploaded.SHA256 != store.HashBytes(uploadData) {
			t.Fatalf("upload artifact = %+v err=%v", uploaded, err)
		}
		prompt := []byte(`{"prompt":"publish the workspace result","wait":true}`)
		call("POST", "/api/v1/sessions/a/prompt", prompt, 200)
		items := listArtifacts(t, h, "a")
		if len(items) != 2 || items[0].ID != uploaded.ID || items[1].Kind != "output" || items[1].Size != size {
			t.Fatalf("artifacts = %+v", items)
		}
		if got := downloadArtifact(t, h, "a", uploaded.ID); !bytes.Equal(got, uploadData) {
			t.Fatal("uploaded 20 MiB download mismatch")
		}
		if got := downloadArtifact(t, h, "a", items[1].ID); !bytes.Equal(got, workspaceData) {
			t.Fatal("published 20 MiB download mismatch")
		}
	}
	if err := srv.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := rt.Close(); err != nil {
		t.Fatal(err)
	}

	// Refresh/reopen: session history and both 20 MiB snapshots remain downloadable.
	rt2, srv2 := open()
	defer func() {
		_ = srv2.Shutdown(context.Background())
		_ = rt2.Close()
	}()
	h2 := srv2.Handler()
	items := listArtifacts(t, h2, "a")
	if len(items) != 2 || items[0].SHA256 != store.HashBytes(uploadData) || items[1].SHA256 != store.HashBytes(workspaceData) {
		t.Fatalf("reopened artifacts = %+v", items)
	}
	if got := downloadArtifact(t, h2, "a", items[0].ID); !bytes.Equal(got, uploadData) {
		t.Fatal("reopened upload download mismatch")
	}
	if got := downloadArtifact(t, h2, "a", items[1].ID); !bytes.Equal(got, workspaceData) {
		t.Fatal("reopened output download mismatch")
	}
	if got, err := os.ReadFile(filepath.Join(ws, "result.bin")); err != nil || !bytes.Equal(got, workspaceData) {
		t.Fatalf("workspace copy changed: %v", err)
	}
}

func listArtifacts(t *testing.T, h http.Handler, sid string) []protocol.Artifact {
	t.Helper()
	r := httptest.NewRequest("GET", "/api/v1/sessions/"+sid+"/artifacts", nil)
	r.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("list artifacts: %d %s", w.Code, w.Body.String())
	}
	var body struct {
		Artifacts []protocol.Artifact `json:"artifacts"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Artifacts
}

func downloadArtifact(t *testing.T, h http.Handler, sid, id string) []byte {
	t.Helper()
	r := httptest.NewRequest("GET", "/api/v1/sessions/"+sid+"/artifacts/"+id, nil)
	r.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("download %s: %d %s", id, w.Code, w.Body.String())
	}
	if !strings.HasPrefix(w.Header().Get("ETag"), `"`) || w.Header().Get("Content-Disposition") == "" {
		t.Fatalf("download headers = %v", w.Header())
	}
	return w.Body.Bytes()
}
