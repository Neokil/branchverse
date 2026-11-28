package webui_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Neokil/branchverse/internal/webui"
)

func get(handler http.Handler, method, path string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(method, path, nil))
	return response
}

func TestHandler(t *testing.T) {
	handler := webui.Handler(fstest.MapFS{
		"index.html":      {Data: []byte("<html>overview</html>")},
		"assets/app-1.js": {Data: []byte("script")},
		".gitkeep":        {},
	})

	index := get(handler, http.MethodGet, "/")
	if index.Code != 200 || !strings.Contains(index.Body.String(), "overview") {
		t.Fatalf("index = %d %q", index.Code, index.Body)
	}
	if !strings.Contains(index.Header().Get("Content-Security-Policy"), "default-src 'self'") ||
		index.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("headers = %v", index.Header())
	}
	script := get(handler, http.MethodGet, "/assets/app-1.js")
	if script.Code != 200 || !strings.Contains(script.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("script = %d %v", script.Code, script.Header())
	}
	for _, path := range []string{"/assets/", "/assets", "/.gitkeep", "/missing", "/../webui.go"} {
		if response := get(handler, http.MethodGet, path); response.Code != 404 {
			t.Errorf("%s = %d, want 404", path, response.Code)
		}
	}
	if response := get(handler, http.MethodPost, "/"); response.Code != 405 {
		t.Errorf("POST = %d", response.Code)
	}
}

func TestMissingFrontend(t *testing.T) {
	response := get(webui.Handler(fstest.MapFS{}), http.MethodGet, "/")
	if response.Code != 404 || !strings.Contains(response.Body.String(), "make build") {
		t.Errorf("response = %d %q", response.Code, response.Body)
	}
}

func TestEmbeddedAssets(t *testing.T) {
	if _, err := webui.Assets(); err != nil {
		t.Fatal(err)
	}
}
