package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func get(t *testing.T, h http.Handler, path string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
	body, _ := io.ReadAll(rec.Result().Body)
	return rec.Code, string(body)
}

func TestHandlerServesBuiltUI(t *testing.T) {
	fsys := fstest.MapFS{
		"dist/index.html":    {Data: []byte("<title>thin-HA</title>")},
		"dist/assets/app.js": {Data: []byte("console.log(1)")},
	}
	h := handlerFor(fsys)

	if code, body := get(t, h, "/"); code != http.StatusOK || !strings.Contains(body, "<title>thin-HA</title>") {
		t.Fatalf("GET / = %d %q", code, body)
	}
	if code, _ := get(t, h, "/assets/app.js"); code != http.StatusOK {
		t.Fatalf("GET /assets/app.js = %d", code)
	}
}

func TestHandlerWithoutUI(t *testing.T) {
	h := handlerFor(fstest.MapFS{"dist/.gitkeep": {}})
	code, body := get(t, h, "/")
	if code != http.StatusOK || !strings.Contains(body, "make web") {
		t.Fatalf("GET / = %d %q", code, body)
	}
}

func TestEmbeddedHandler(t *testing.T) {
	// Works with or without a built UI in internal/web/dist.
	if code, _ := get(t, Handler(), "/"); code != http.StatusOK {
		t.Fatalf("GET / = %d", code)
	}
}
