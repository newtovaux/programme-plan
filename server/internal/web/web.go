// Package web serves the Programme Plan app itself, so the app and the API can share one origin.
//
// programme-plan.html at the repository root is the source of truth. A copy lives in this directory because
// embedding cannot reach outside the module; `make sync-web` refreshes it and TestEmbeddedAppIsCurrent fails if it is stale.
package web

import (
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

//go:embed programme-plan.html
var page []byte

var scriptRe = regexp.MustCompile(`(?s)<script[^>]*>(.*?)</script>`)

// Page is the embedded app plus the headers it is served with.
type Page struct {
	body []byte
	etag string
	csp  string
}

// New prepares the embedded app. The Content-Security-Policy allows exactly the inline scripts the file contains
// (by hash) and nothing else, so injected markup cannot run script. Styles may be inline: the app sets style attributes.
// connect-src is the server's own origin, which is where the app is meant to save.
func New() *Page { return newPage(page) }

func newPage(body []byte) *Page {
	var srcs []string
	for _, m := range scriptRe.FindAllSubmatch(body, -1) {
		h := sha256.Sum256(m[1])
		srcs = append(srcs, "'sha256-"+base64.StdEncoding.EncodeToString(h[:])+"'")
	}
	script := "'none'"
	if len(srcs) > 0 {
		script = strings.Join(srcs, " ")
	}
	sum := sha256.Sum256(body)
	return &Page{
		body: body,
		etag: `"` + base64.RawURLEncoding.EncodeToString(sum[:12]) + `"`,
		csp: "default-src 'none'; script-src " + script + "; style-src 'unsafe-inline'; img-src data:; " +
			"connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'",
	}
}

// ServeHTTP answers GET and HEAD with the app.
func (p *Page) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", p.csp)
	h.Set("Cache-Control", "no-cache") // revalidate each time, so an upgraded server serves the new app at once
	h.Set("ETag", p.etag)
	if r.Header.Get("If-None-Match") == p.etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Length", strconv.Itoa(len(p.body)))
	if r.Method != http.MethodHead {
		w.Write(p.body)
	}
}
