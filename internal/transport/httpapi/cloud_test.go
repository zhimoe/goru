package httpapi

import (
	"context"
	"encoding/json/v2"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhimoe/mote/internal/core/runtime"
	"github.com/zhimoe/mote/internal/protocol"
	"github.com/zhimoe/mote/internal/store"
)

func TestWorkspaceFilesAndProbes(t *testing.T) {
	for _, backend := range []string{"sqlite", "memory"} {
		t.Run(backend, func(t *testing.T) {
			home, dir := t.TempDir(), t.TempDir()
			t.Setenv("MOTE_DATA_DIR", home)
			t.Setenv("MOTE_CONFIG_DIR", home)
			write := func(path, body string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			write(filepath.Join(home, "config.json"), `{"files":{"max_upload_bytes":4,"max_session_artifacts":3}}`)
			rt, err := runtime.New(t.Context(), runtime.Options{Workspace: dir, EnableFiles: true, InMemoryStore: backend == "memory", DisableMCP: true, ApprovalMode: "auto", CustomProvider: &publisher{}})
			if err != nil {
				t.Fatal(err)
			}
			defer rt.Close()
			s := NewServer(rt, "secret", true)
			defer s.Shutdown(context.Background())
			h := s.Handler()
			call := func(method, path, body string, status int) *httptest.ResponseRecorder {
				t.Helper()
				r := httptest.NewRequest(method, path, strings.NewReader(body))
				if strings.HasPrefix(path, "/api") && status != 401 {
					r.Header.Set("Authorization", "Bearer secret")
				}
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				if w.Code != status {
					t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
				}
				return w
			}
			call("GET", "/healthz", "", 200)
			call("GET", "/readyz", "", 200)
			const base = "/api/v1/sessions"
			const upload = base + "/a/uploads"
			call("POST", base, `{"id":"a"}`, 201)
			call("POST", upload+"?name=a", "12345", 413)
			inputs := filepath.Join(dir, "inputs")
			if err := os.Mkdir(inputs, 0700); err != nil {
				t.Fatal(err)
			}
			source := filepath.Join(inputs, "x")
			write(source, "data")
			body := `{"path":"inputs/x","sha256":"` + store.HashBytes([]byte("data")) + `"}`
			const register = upload + "/register"
			call("POST", register, body, 401)
			call("POST", register, strings.Replace(body, "inputs/x", "inputs/../x", 1), 400)
			call("POST", register, strings.Replace(body, store.HashBytes([]byte("data")), strings.Repeat("0", 64), 1), 400)
			if os.Symlink("x", filepath.Join(inputs, "link")) == nil {
				call("POST", register, strings.Replace(body, "inputs/x", "inputs/link", 1), 400)
			}
			artifact := func(path, data string) protocol.Artifact {
				t.Helper()
				var a protocol.Artifact
				if err := json.Unmarshal(call("POST", path, data, 201).Body.Bytes(), &a); err != nil {
					t.Fatal(err)
				}
				return a
			}
			mounted := artifact(register, body)
			write(source, "new")
			if got := call("GET", base+"/a/artifacts/"+mounted.ID, "", 200).Body.String(); got != "data" {
				t.Fatal(got)
			}
			first := artifact(upload+"?name=x", "data")
			second := artifact(upload+"?name=y", "data")
			write(filepath.Join(dir, second.Path), "edit")
			call("POST", upload+"?name=z", "data", 409)
			w := call("DELETE", base+"/a?purge_files=true", "", 204)
			if w.Header().Get("Mote-Retained-Uploads") != "1" {
				t.Fatal(w.Header())
			}
			if _, err := os.Stat(filepath.Dir(filepath.Join(dir, first.Path))); !os.IsNotExist(err) {
				t.Fatalf("managed upload left behind: %v", err)
			}
			for path, want := range map[string]string{source: "new", filepath.Join(dir, second.Path): "edit"} {
				if b, err := os.ReadFile(path); err != nil || string(b) != want {
					t.Fatal(path, err, string(b))
				}
			}
			if err := os.Rename(dir, dir+"-moved"); err != nil {
				t.Fatal(err)
			}
			call("GET", "/readyz", "", 503)
			if err := os.Rename(dir+"-moved", dir); err != nil {
				t.Fatal(err)
			}
			if backend == "sqlite" {
				if err := rt.Store.Close(); err != nil {
					t.Fatal(err)
				}
				call("GET", "/readyz", "", 503)
			}
			if err := s.Shutdown(t.Context()); err != nil {
				t.Fatal(err)
			}
			call("GET", "/readyz", "", 503)
			call("GET", "/healthz", "", 200)
		})
	}
}

func TestMissingRequiredMCP(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MOTE_CONFIG_DIR", home)
	t.Setenv("MOTE_DATA_DIR", home)
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"mcp_servers":{"docs":{"enabled":true,"required":true,"command":"unused"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	rt, err := runtime.New(t.Context(), runtime.Options{Workspace: t.TempDir(), DisableMCP: true, InMemoryStore: true, CustomProvider: &publisher{}})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	s := NewServer(rt, "secret", false)
	defer s.Shutdown(context.Background())
	if s.ready(t.Context()) {
		t.Fatal("required MCP unavailable")
	}
}
