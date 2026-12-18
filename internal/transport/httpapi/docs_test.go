package httpapi

import (
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"testing"

	"github.com/zhimoe/mote/internal/core/runtime"
)

func TestDocumentedRoutesRequireAuth(t *testing.T) {
	doc, err := os.ReadFile("../../../docs/web-api.md")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MOTE_CONFIG_DIR", t.TempDir())
	t.Setenv("MOTE_DATA_DIR", t.TempDir())
	rt, err := runtime.New(t.Context(), runtime.Options{Workspace: t.TempDir(), InMemoryStore: true, EnableFiles: true, DisableMCP: true, CustomProvider: &publisher{}})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	handler := NewServer(rt, "token", true).Handler()
	routes := regexp.MustCompile(`(GET|POST|PUT|PATCH|DELETE) (/api/v1/[a-zA-Z0-9_{}./-]+)`).FindAllStringSubmatch(string(doc), -1)
	if len(routes) == 0 {
		t.Fatal("no HTTP routes found in docs/web-api.md")
	}
	param := regexp.MustCompile(`[{][^}]+[}]`)
	for _, route := range routes {
		req := httptest.NewRequest(route[1], param.ReplaceAllString(route[2], "example"), nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if req.Pattern != route[0] || w.Code != http.StatusUnauthorized {
			t.Errorf("docs/web-api.md: %s matched %q, status %d", route[0], req.Pattern, w.Code)
		}
	}
}
