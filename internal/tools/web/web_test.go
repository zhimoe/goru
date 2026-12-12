package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type redirectTransport struct{ url string }

func (rt redirectTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	rr, err := http.NewRequestWithContext(r.Context(), r.Method, rt.url, r.Body)
	if err != nil {
		return nil, err
	}
	rr.Header = r.Header.Clone()
	return http.DefaultTransport.RoundTrip(rr)
}
func TestProviders(t *testing.T) {
	for name, fn := range map[string]func(context.Context, *http.Client, string, string, int) (string, error){
		"brave": searchBrave, "tavily": searchTavily, "searxng": searchSearXNG,
		"ddg": func(ctx context.Context, c *http.Client, _, q string, l int) (string, error) {
			return searchDuckDuckGo(ctx, c, q, l)
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/ok":
					w.Write([]byte(`{"results":[{"title":"fixture"}],"web":{"results":[{"title":"fixture"}]}}`))
				case "/large":
					w.Write([]byte(strings.Repeat("a", 512*1024+1)))
				case "/slow":
					r.Body.Close()
					<-r.Context().Done()
				case "/invalid":
					w.Write([]byte("{"))
				default:
					w.WriteHeader(502)
				}
			}))
			defer srv.Close()
			call := func(ctx context.Context, path string) (string, error) {
				return fn(ctx, &http.Client{Transport: redirectTransport{srv.URL + path}, Timeout: 300 * time.Millisecond}, srv.URL, "abc", 2)
			}
			if out, err := call(t.Context(), "/ok"); err != nil || !strings.Contains(out, "fixture") {
				t.Error(out, err)
			}
			for _, path := range []string{"/large", "/bad", "/invalid", "/slow"} {
				if name == "ddg" && path == "/invalid" {
					continue
				}
				if _, err := call(t.Context(), path); err == nil {
					t.Error("accepted", path)
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if _, err := call(ctx, "/ok"); !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
		})
	}
}
