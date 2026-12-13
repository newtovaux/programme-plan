package web

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestEmbeddedAppIsCurrent(t *testing.T) {
	src, err := os.ReadFile("../../../programme-plan.html")
	if err != nil {
		t.Skip("repository root not available: ", err)
	}
	if !bytes.Equal(src, page) {
		t.Fatal("internal/web/programme-plan.html is out of date: run `make sync-web` in server/")
	}
}

func TestServesTheApp(t *testing.T) {
	p := New()
	w := httptest.NewRecorder()
	p.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") || !bytes.Equal(w.Body.Bytes(), page) {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	csp := w.Header().Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "script-src 'sha256-", "frame-ancestors 'none'", "connect-src 'self'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP %q lacks %q", csp, want)
		}
	}
	if strings.Contains(csp, "script-src 'unsafe-inline'") || strings.Contains(csp, "'unsafe-eval'") {
		t.Errorf("script policy is too loose: %s", csp)
	}
}

func TestHeadAndConditionalGet(t *testing.T) {
	p := New()
	w := httptest.NewRecorder()
	p.ServeHTTP(w, httptest.NewRequest("HEAD", "/", nil))
	if w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Content-Length") == "" {
		t.Errorf("HEAD: %d len %d", w.Code, w.Body.Len())
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("If-None-Match", w.Header().Get("ETag"))
	w = httptest.NewRecorder()
	p.ServeHTTP(w, r)
	if w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Errorf("conditional GET: %d", w.Code)
	}
}

func TestScriptHashMatchesAndIsStrict(t *testing.T) {
	p := newPage([]byte(`<html><script>alert(1)</script><script src="x"></script></html>`))
	if n := strings.Count(p.csp, "'sha256-"); n != 2 {
		t.Errorf("want a hash per script, got %d in %s", n, p.csp)
	}
	if q := newPage([]byte(`<p>no scripts</p>`)); !strings.Contains(q.csp, "script-src 'none'") {
		t.Errorf("no scripts should mean none allowed: %s", q.csp)
	}
}
