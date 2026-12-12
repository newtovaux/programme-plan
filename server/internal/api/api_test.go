package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/newtovaux/planserver/internal/auth"
	"github.com/newtovaux/planserver/internal/config"
	"github.com/newtovaux/planserver/internal/db"
	"github.com/newtovaux/planserver/internal/middleware"
	"github.com/newtovaux/planserver/internal/store"
)

const origin = "https://plan.example.com"

var fastParams = auth.Params{Memory: 8, Time: 1, Threads: 1, KeyLen: 32, SaltLen: 16}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

type env struct {
	t     *testing.T
	srv   *Server
	st    *store.Store
	h     http.Handler
	clk   *clock
	logs  *bytes.Buffer
	users map[string]store.User
}

func newEnv(t *testing.T, mod ...func(*config.Config)) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{AppOrigin: origin, MaxBlobBytes: 200 << 10, SessionIdle: 24 * time.Hour, SessionMax: 72 * time.Hour}
	for _, m := range mod {
		m(&cfg)
	}
	clk := &clock{t: time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)}
	st := store.New(d, store.Options{SessionIdle: cfg.SessionIdle, SessionMax: cfg.SessionMax, Now: clk.Now})
	logs := &bytes.Buffer{}
	srv, err := New(cfg, st, slog.New(slog.NewJSONHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.SetPasswordParams(fastParams); err != nil {
		t.Fatal(err)
	}
	return &env{t: t, srv: srv, st: st, h: srv.Handler(), clk: clk, logs: logs, users: map[string]store.User{}}
}

// user creates an account with the given password and returns its id.
func (e *env) user(email, password string) store.User {
	e.t.Helper()
	hash := ""
	if password != "" {
		hash, _ = auth.Hash(password, fastParams)
	}
	u, err := e.st.CreateUser(context.Background(), email, strings.Split(email, "@")[0], hash)
	if err != nil {
		e.t.Fatal(err)
	}
	e.users[email] = u
	return u
}

type resp struct {
	*httptest.ResponseRecorder
}

func (r resp) json() map[string]any {
	var m map[string]any
	if err := json.Unmarshal(r.Body.Bytes(), &m); err != nil {
		r.Result().Body.Close()
		panic("response is not JSON: " + r.Body.String())
	}
	return m
}

func (r resp) errCode() string {
	e, _ := r.json()["error"].(map[string]any)
	c, _ := e["code"].(string)
	return c
}

func (r resp) cookie() *http.Cookie {
	for _, c := range r.Result().Cookies() {
		if c.Name == middleware.SessionCookie {
			return c
		}
	}
	return nil
}

type opt func(*http.Request)

func hdr(k, v string) opt { return func(r *http.Request) { r.Header.Set(k, v) } }
func delHdr(k string) opt { return func(r *http.Request) { r.Header.Del(k) } }
func session(c *http.Cookie) opt {
	return func(r *http.Request) {
		if c != nil {
			r.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
		}
	}
}

// do sends a request with the Origin and Content-Type a browser would send for non-GET.
func (e *env) do(method, path string, body any, opts ...opt) resp {
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	case []byte:
		rd = bytes.NewReader(b)
	default:
		j, err := json.Marshal(b)
		if err != nil {
			e.t.Fatal(err)
		}
		rd = bytes.NewReader(j)
	}
	r := httptest.NewRequest(method, path, rd)
	if method != http.MethodGet {
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
	}
	for _, o := range opts {
		o(r)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return resp{w}
}

func (e *env) login(email, password string) *http.Cookie {
	e.t.Helper()
	w := e.do("POST", "/api/auth/login", map[string]string{"email": email, "password": password})
	if w.Code != 200 {
		e.t.Fatalf("login %s: %d %s", email, w.Code, w.Body)
	}
	return w.cookie()
}

const pw = "a perfectly fine passphrase"

func TestHealthAndHeaders(t *testing.T) {
	e := newEnv(t)
	for _, tc := range []struct{ method, path string }{{"GET", "/healthz"}, {"GET", "/api/me"}, {"GET", "/nope"}, {"POST", "/api/auth/login"}} {
		w := e.do(tc.method, tc.path, "{}")
		for k, want := range map[string]string{
			"Cache-Control":           "no-store",
			"X-Content-Type-Options":  "nosniff",
			"Referrer-Policy":         "no-referrer",
			"Content-Security-Policy": "default-src 'none'; frame-ancestors 'none'",
		} {
			if got := w.Header().Get(k); got != want {
				t.Errorf("%s %s: %s = %q, want %q", tc.method, tc.path, k, got, want)
			}
		}
	}
	if w := e.do("GET", "/healthz", nil); w.Code != 200 || w.json()["status"] != "ok" {
		t.Errorf("healthz: %d %s", w.Code, w.Body)
	}
}

func TestJSONErrorsForUnknownRoutesAndMethods(t *testing.T) {
	e := newEnv(t)
	if w := e.do("GET", "/api/nothing", nil); w.Code != 404 || w.errCode() != "not_found" || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Errorf("unknown route: %d %q %s", w.Code, w.Header().Get("Content-Type"), w.Body)
	}
	if w := e.do("DELETE", "/healthz", nil); w.Code != 405 || w.errCode() != "method_not_allowed" {
		t.Errorf("wrong method: %d %s", w.Code, w.Body)
	}
}

func TestLoginLogoutMe(t *testing.T) {
	e := newEnv(t)
	e.user("ann@example.com", pw)

	if w := e.do("GET", "/api/me", nil); w.Code != 401 || w.errCode() != "unauthenticated" {
		t.Errorf("no cookie: %d %s", w.Code, w.Body)
	}
	w := e.do("POST", "/api/auth/login", map[string]string{"email": " ANN@example.com ", "password": pw})
	if w.Code != 200 || w.json()["email"] != "ann@example.com" || w.json()["has_password"] != true {
		t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	c := w.cookie()
	if c == nil || c.Name != "__Host-session" || !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" || c.MaxAge <= 0 {
		t.Errorf("cookie attributes: %+v", c)
	}
	if strings.Contains(w.Body.String(), "password") && strings.Contains(w.Body.String(), "hash") {
		t.Error("login response leaks hash data")
	}
	if me := e.do("GET", "/api/me", nil, session(c)); me.Code != 200 || me.json()["display_name"] != "ann" {
		t.Errorf("me: %d %s", me.Code, me.Body)
	}

	// A second login issues a different token; the first stays valid until logout.
	c2 := e.login("ann@example.com", pw)
	if c2.Value == c.Value {
		t.Error("login reused a session token")
	}
	if lo := e.do("POST", "/api/auth/logout", nil, session(c)); lo.Code != 204 {
		t.Errorf("logout: %d", lo.Code)
	} else if cc := lo.cookie(); cc == nil || cc.MaxAge >= 0 {
		t.Errorf("logout did not clear the cookie: %+v", cc)
	}
	if me := e.do("GET", "/api/me", nil, session(c)); me.Code != 401 {
		t.Errorf("a logged-out session still works: %d", me.Code)
	}
	if me := e.do("GET", "/api/me", nil, session(c2)); me.Code != 200 {
		t.Errorf("logging out one session ended another: %d", me.Code)
	}
}

func TestLoginFailuresAreIndistinguishable(t *testing.T) {
	e := newEnv(t)
	e.user("ann@example.com", pw)
	e.user("passkeyonly@example.com", "")
	var bodies []string
	for _, tc := range []struct{ name, email, password string }{
		{"wrong password", "ann@example.com", "not the password!!"},
		{"unknown email", "ghost@example.com", pw},
		{"account without a password", "passkeyonly@example.com", pw},
		{"empty password", "ann@example.com", ""},
		{"huge password", "ann@example.com", strings.Repeat("x", 5000)},
	} {
		w := e.do("POST", "/api/auth/login", map[string]string{"email": tc.email, "password": tc.password})
		if w.Code != 401 || w.errCode() != "invalid_credentials" || w.cookie() != nil {
			t.Errorf("%s: %d %s", tc.name, w.Code, w.Body)
		}
		bodies = append(bodies, w.Body.String())
	}
	for _, b := range bodies[1:] {
		if b != bodies[0] {
			t.Errorf("failure bodies differ: %q vs %q", b, bodies[0])
		}
	}
}

func TestLoginRehashesOldParameters(t *testing.T) {
	e := newEnv(t)
	u := e.user("ann@example.com", pw)
	raised := fastParams
	raised.Time = 2
	if err := e.srv.SetPasswordParams(raised); err != nil {
		t.Fatal(err)
	}
	e.login("ann@example.com", pw)
	got, _ := e.st.UserByID(context.Background(), u.ID)
	if auth.NeedsRehash(got.PasswordHash, raised) {
		t.Error("the hash was not upgraded to the new parameters at login")
	}
	if ok, _ := auth.Verify(pw, got.PasswordHash); !ok {
		t.Error("the upgraded hash no longer verifies")
	}
}

func TestSessionExpiry(t *testing.T) {
	e := newEnv(t)
	e.user("ann@example.com", pw)
	c := e.login("ann@example.com", pw)
	e.clk.Add(23 * time.Hour)
	if w := e.do("GET", "/api/me", nil, session(c)); w.Code != 200 {
		t.Fatalf("inside the idle window: %d", w.Code)
	}
	e.clk.Add(25 * time.Hour)
	if w := e.do("GET", "/api/me", nil, session(c)); w.Code != 401 {
		t.Errorf("idle timeout not enforced: %d", w.Code)
	}
	c = e.login("ann@example.com", pw)
	for range 4 { // active every 20h, so never idle, but the 72h absolute lifetime still ends it
		e.clk.Add(20 * time.Hour)
		if w := e.do("GET", "/api/me", nil, session(c)); w.Code == 401 {
			return
		}
	}
	t.Error("absolute session lifetime not enforced")
}

func TestCSRFChecks(t *testing.T) {
	e := newEnv(t)
	e.user("ann@example.com", pw)
	login := map[string]string{"email": "ann@example.com", "password": pw}
	tests := []struct {
		name string
		opts []opt
		want int
		code string
	}{
		{"correct", nil, 200, ""},
		{"wrong origin", []opt{hdr("Origin", "https://evil.example.com")}, 403, "bad_origin"},
		{"origin with extra path-ish suffix", []opt{hdr("Origin", origin+".evil.com")}, 403, "bad_origin"},
		{"http origin", []opt{hdr("Origin", "http://plan.example.com")}, 403, "bad_origin"},
		{"missing origin", []opt{delHdr("Origin")}, 403, "bad_origin"},
		{"null origin", []opt{hdr("Origin", "null")}, 403, "bad_origin"},
		{"form content type", []opt{hdr("Content-Type", "application/x-www-form-urlencoded")}, 415, "unsupported_media_type"},
		{"text/plain", []opt{hdr("Content-Type", "text/plain")}, 415, "unsupported_media_type"},
		{"missing content type", []opt{delHdr("Content-Type")}, 415, "unsupported_media_type"},
		{"json with charset", []opt{hdr("Content-Type", "application/json; charset=utf-8")}, 200, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := e.do("POST", "/api/auth/login", login, tc.opts...)
			if w.Code != tc.want || (tc.code != "" && w.errCode() != tc.code) {
				t.Errorf("%d %s", w.Code, w.Body)
			}
		})
	}
	// The check applies to every non-GET method, and GET needs no Origin.
	c := e.login("ann@example.com", pw)
	for _, m := range []string{"PUT", "PATCH", "DELETE", "POST"} {
		if w := e.do(m, "/api/plans/x", "{}", session(c), hdr("Origin", "https://evil.example.com")); w.Code != 403 {
			t.Errorf("%s with a foreign origin: %d", m, w.Code)
		}
	}
	if w := e.do("GET", "/api/me", nil, session(c)); w.Code != 200 {
		t.Errorf("GET: %d", w.Code)
	}
}

func TestBodyHandling(t *testing.T) {
	e := newEnv(t)
	e.user("ann@example.com", pw)
	tests := []struct {
		name string
		body string
		want int
		code string
	}{
		{"unknown field", `{"email":"a@b.c","password":"x","admin":true}`, 400, "bad_json"},
		{"trailing data", `{"email":"a@b.c","password":"x"} {}`, 400, "bad_json"},
		{"not json", `nope`, 400, "bad_json"},
		{"wrong type", `{"email":5}`, 400, "bad_json"},
		{"empty", ``, 400, "bad_json"},
		{"over the small limit", `{"email":"` + strings.Repeat("a", 20<<10) + `"}`, 413, "too_large"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if w := e.do("POST", "/api/auth/login", tc.body); w.Code != tc.want || w.errCode() != tc.code {
				t.Errorf("%d %s", w.Code, w.Body)
			}
		})
	}
}

func (e *env) createPlan(c *http.Cookie, name string, blob any) resp {
	return e.do("POST", "/api/plans", map[string]any{"name": name, "blob": blob}, session(c))
}

func TestPlanLifecycle(t *testing.T) {
	e := newEnv(t)
	e.user("ann@example.com", pw)
	c := e.login("ann@example.com", pw)

	w := e.createPlan(c, "  Alpha  ", map[string]any{"workstreams": []any{}})
	if w.Code != 201 || w.Header().Get("ETag") != `"1"` || w.json()["name"] != "Alpha" || w.json()["role"] != "owner" || w.json()["version"] != float64(1) {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	id := w.json()["id"].(string)
	if w.Header().Get("Location") != "/api/plans/"+id {
		t.Errorf("Location = %q", w.Header().Get("Location"))
	}

	g := e.do("GET", "/api/plans/"+id, nil, session(c))
	if g.Code != 200 || g.Header().Get("ETag") != `"1"` {
		t.Fatalf("get: %d %s", g.Code, g.Body)
	}
	if b := g.json()["blob"].(map[string]any); b["workstreams"] == nil {
		t.Errorf("blob came back as %v", b)
	}

	save := func(etag string, blob any, extra ...opt) resp {
		opts := append([]opt{session(c)}, extra...)
		if etag != "" {
			opts = append(opts, hdr("If-Match", etag))
		}
		return e.do("PUT", "/api/plans/"+id, map[string]any{"blob": blob, "note": "edit"}, opts...)
	}
	if w := save("", map[string]any{"n": 2}); w.Code != 428 || w.errCode() != "precondition_required" {
		t.Errorf("no If-Match: %d %s", w.Code, w.Body)
	}
	for _, bad := range []string{"abc", `""`, `"0"`, `"-1"`, `"1.5"`} {
		if w := save(bad, map[string]any{"n": 2}); w.Code != 400 || w.errCode() != "bad_if_match" {
			t.Errorf("If-Match %s: %d %s", bad, w.Code, w.Body)
		}
	}
	if w := save(`"1"`, map[string]any{"n": 2}); w.Code != 200 || w.Header().Get("ETag") != `"2"` || w.json()["version"] != float64(2) {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	if w := save(`"1"`, map[string]any{"n": "stale"}); w.Code != 409 || w.errCode() != "version_conflict" {
		t.Errorf("stale save: %d %s", w.Code, w.Body)
	} else {
		er := w.json()["error"].(map[string]any)
		if er["current_version"] != float64(2) || er["saved_by"] != "ann" || er["saved_at"] != "2027-01-02T03:04:05Z" {
			t.Errorf("conflict details: %v", er)
		}
		if w.Header().Get("ETag") != `"2"` {
			t.Errorf("conflict ETag = %q", w.Header().Get("ETag"))
		}
	}
	if w := save(`"2"`, map[string]any{"n": 3}); w.Code != 200 { // unquoted is not what we document, but a quoted current one works
		t.Errorf("%d", w.Code)
	}

	g = e.do("GET", "/api/plans/"+id, nil, session(c))
	if b := g.json()["blob"].(map[string]any); b["n"] != float64(3) || g.json()["version"] != float64(3) {
		t.Errorf("after saves: %s", g.Body)
	}

	vs := e.do("GET", "/api/plans/"+id+"/versions", nil, session(c))
	list := vs.json()["versions"].([]any)
	if vs.Code != 200 || len(list) != 3 || list[0].(map[string]any)["version"] != float64(3) {
		t.Fatalf("versions: %d %s", vs.Code, vs.Body)
	}
	if _, has := list[0].(map[string]any)["blob"]; has {
		t.Error("the version list includes blobs")
	}
	v1 := e.do("GET", "/api/plans/"+id+"/versions/1", nil, session(c))
	if v1.Code != 200 || v1.json()["blob"].(map[string]any)["workstreams"] == nil || v1.json()["version"] != float64(1) {
		t.Errorf("version 1: %d %s", v1.Code, v1.Body)
	}
	for _, v := range []string{"9", "0", "x", "-1"} {
		if w := e.do("GET", "/api/plans/"+id+"/versions/"+v, nil, session(c)); w.Code != 404 {
			t.Errorf("version %s: %d", v, w.Code)
		}
	}

	l := e.do("GET", "/api/plans", nil, session(c))
	plans := l.json()["plans"].([]any)
	if l.Code != 200 || len(plans) != 1 {
		t.Fatalf("list: %d %s", l.Code, l.Body)
	}
	if p := plans[0].(map[string]any); p["id"] != id || p["version"] != float64(3) || p["role"] != "owner" || p["owner_name"] != "ann" || p["blob"] != nil || p["updated_at"] == nil {
		t.Errorf("list entry: %v", p)
	}
}

func TestPlanInputValidation(t *testing.T) {
	e := newEnv(t)
	e.user("ann@example.com", pw)
	c := e.login("ann@example.com", pw)
	obj := map[string]any{}
	tests := []struct {
		name string
		body any
		want int
		code string
	}{
		{"missing blob", map[string]any{"name": "A"}, 422, "invalid_plan"},
		{"null blob", `{"name":"A","blob":null}`, 422, "invalid_plan"},
		{"array blob", map[string]any{"name": "A", "blob": []any{1}}, 422, "invalid_plan"},
		{"string blob", map[string]any{"name": "A", "blob": "x"}, 422, "invalid_plan"},
		{"number blob", map[string]any{"name": "A", "blob": 5}, 422, "invalid_plan"},
		{"empty name", map[string]any{"name": "  ", "blob": obj}, 422, "invalid_name"},
		{"long name", map[string]any{"name": strings.Repeat("x", 201), "blob": obj}, 422, "invalid_name"},
		{"control char in name", map[string]any{"name": "a\u0000b", "blob": obj}, 422, "invalid_name"},
		{"long note", map[string]any{"name": "A", "blob": obj, "note": strings.Repeat("x", 501)}, 422, "invalid_note"},
		{"unknown field", map[string]any{"name": "A", "blob": obj, "owner": "me"}, 400, "bad_json"},
		{"blob over limit", `{"name":"A","blob":{"x":"` + strings.Repeat("a", 210<<10) + `"}}`, 413, "too_large"},
		{"body far over limit", `{"name":"A","blob":{"x":"` + strings.Repeat("a", 400<<10) + `"}}`, 413, "too_large"},
		{"ok at 100 KB", `{"name":"A","blob":{"x":"` + strings.Repeat("a", 100<<10) + `"}}`, 201, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := e.do("POST", "/api/plans", tc.body, session(c))
			if w.Code != tc.want || (tc.code != "" && w.errCode() != tc.code) {
				t.Errorf("%d %.200s", w.Code, w.Body)
			}
		})
	}
	// A rejected save leaves the plan alone.
	id := e.createPlan(c, "A", obj).json()["id"].(string)
	if w := e.do("PUT", "/api/plans/"+id, map[string]any{"blob": []any{}}, session(c), hdr("If-Match", `"1"`)); w.Code != 422 {
		t.Errorf("%d", w.Code)
	}
	if g := e.do("GET", "/api/plans/"+id, nil, session(c)); g.json()["version"] != float64(1) {
		t.Error("a rejected save changed the version")
	}
}

func TestCustomBlobValidatorHook(t *testing.T) {
	e := newEnv(t)
	e.srv.ValidateBlob = func(b json.RawMessage) error {
		if !bytes.Contains(b, []byte(`"workstreams"`)) {
			return io.ErrUnexpectedEOF
		}
		return nil
	}
	e.h = e.srv.Handler()
	e.user("ann@example.com", pw)
	c := e.login("ann@example.com", pw)
	if w := e.createPlan(c, "A", map[string]any{"x": 1}); w.Code != 422 {
		t.Errorf("hook ignored: %d", w.Code)
	}
	if w := e.createPlan(c, "A", map[string]any{"workstreams": 1}); w.Code != 201 {
		t.Errorf("hook rejected a good plan: %d", w.Code)
	}
}

func TestPermissionMatrix(t *testing.T) {
	e := newEnv(t)
	owner := e.user("owner@example.com", pw)
	editor := e.user("editor@example.com", pw)
	viewer := e.user("viewer@example.com", pw)
	e.user("stranger@example.com", pw)
	oc, ec, vc, sc := e.login("owner@example.com", pw), e.login("editor@example.com", pw), e.login("viewer@example.com", pw), e.login("stranger@example.com", pw)

	id := e.createPlan(oc, "Shared", map[string]any{"a": 1}).json()["id"].(string)
	ctx := context.Background()
	e.st.SetAccess(ctx, id, editor.ID, store.RoleEdit)
	e.st.SetAccess(ctx, id, viewer.ID, store.RoleView)
	_ = owner

	put := func(c *http.Cookie, v string) resp {
		return e.do("PUT", "/api/plans/"+id, map[string]any{"blob": map[string]any{"by": v}}, session(c), hdr("If-Match", `"`+v+`"`))
	}
	paths := []string{"/api/plans/" + id, "/api/plans/" + id + "/versions", "/api/plans/" + id + "/versions/1"}

	tests := []struct {
		who      string
		c        *http.Cookie
		read     int
		save     int
		wantRole string
	}{
		{"owner", oc, 200, 200, "owner"},
		{"editor", ec, 200, 200, "edit"},
		{"viewer", vc, 200, 403, "view"},
		{"stranger", sc, 404, 404, ""},
		{"anonymous", nil, 401, 401, ""},
	}
	ver := 1
	for _, tc := range tests {
		t.Run(tc.who, func(t *testing.T) {
			for _, p := range paths {
				if w := e.do("GET", p, nil, session(tc.c)); w.Code != tc.read {
					t.Errorf("GET %s: %d, want %d", p, w.Code, tc.read)
				}
			}
			w := put(tc.c, itoa(ver))
			if w.Code != tc.save {
				t.Errorf("PUT: %d, want %d (%s)", w.Code, tc.save, w.Body)
			}
			if w.Code == 200 {
				ver++
			}
			if tc.wantRole != "" {
				if g := e.do("GET", "/api/plans/"+id, nil, session(tc.c)); g.json()["role"] != tc.wantRole {
					t.Errorf("role = %v, want %s", g.json()["role"], tc.wantRole)
				}
				if l := e.do("GET", "/api/plans", nil, session(tc.c)); len(l.json()["plans"].([]any)) != 1 {
					t.Errorf("list: %s", l.Body)
				}
			}
		})
	}
	// 404, not 403, for a stranger: the response must be identical to one for a plan that does not exist.
	missing := e.do("GET", "/api/plans/AAAAAAAAAAAAAAAAAAAAAA", nil, session(sc))
	stranger := e.do("GET", "/api/plans/"+id, nil, session(sc))
	if missing.Code != stranger.Code || missing.Body.String() != stranger.Body.String() {
		t.Errorf("a stranger can tell a real plan from a missing one:\n%d %s\n%d %s", stranger.Code, stranger.Body, missing.Code, missing.Body)
	}
	// ...including on write paths, even without If-Match.
	if w := e.do("PUT", "/api/plans/"+id, map[string]any{"blob": map[string]any{}}, session(sc)); w.Code != 404 {
		t.Errorf("stranger PUT without If-Match: %d", w.Code)
	}
	if l := e.do("GET", "/api/plans", nil, session(sc)); len(l.json()["plans"].([]any)) != 0 {
		t.Errorf("the stranger's list is not empty: %s", l.Body)
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestRecoverDoesNotLeak(t *testing.T) {
	logs := &bytes.Buffer{}
	h := middleware.Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { panic("secret internal detail") }),
		middleware.Logger(slog.New(slog.NewJSONHandler(logs, nil)), false), middleware.Recover(slog.New(slog.NewJSONHandler(logs, nil))))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 500 || strings.Contains(w.Body.String(), "secret") || !strings.Contains(w.Body.String(), `"internal"`) {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if !strings.Contains(logs.String(), "secret internal detail") {
		t.Error("the panic was not logged")
	}
}

func TestLogsHoldNoSecrets(t *testing.T) {
	e := newEnv(t)
	e.user("ann@example.com", pw)
	c := e.login("ann@example.com", pw)
	e.do("POST", "/api/auth/login", map[string]string{"email": "ann@example.com", "password": "wrong password here"})
	e.createPlan(c, "Alpha", map[string]any{"secretplancontent": "marker-blob-text"})
	e.do("GET", "/api/me", nil, session(c))
	out := e.logs.String()
	if out == "" {
		t.Fatal("nothing was logged")
	}
	for _, secret := range []string{pw, "wrong password here", c.Value, "marker-blob-text", "secretplancontent", "argon2id"} {
		if strings.Contains(out, secret) {
			t.Errorf("the log contains %q", secret)
		}
	}
	// the audit log must not hold them either
	rows, err := e.st.AuditDump(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{pw, "wrong password here", c.Value, "marker-blob-text", "argon2id", "ann@example.com"} {
		if strings.Contains(rows, secret) {
			t.Errorf("the audit log contains %q", secret)
		}
	}
}

func TestClientIP(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.0.0.5:4444"
	r.Header.Set("X-Forwarded-For", "6.6.6.6, 203.0.113.9")
	for _, tc := range []struct {
		trust bool
		want  string
	}{{false, "10.0.0.5"}, {true, "203.0.113.9"}} {
		if got := middleware.ClientIP(r, tc.trust); got != tc.want {
			t.Errorf("trust=%v: %s, want %s", tc.trust, got, tc.want)
		}
	}
	r.Header.Set("X-Forwarded-For", "garbage")
	if got := middleware.ClientIP(r, true); got != "10.0.0.5" {
		t.Errorf("unparseable XFF: %s", got)
	}
}

// ---- API tokens and CORS ----

func (e *env) token(email string) string {
	e.t.Helper()
	_, tok, err := e.st.CreateAPIToken(context.Background(), e.users[email].ID, "test", 0)
	if err != nil {
		e.t.Fatal(err)
	}
	return tok
}

func bearer(tok string) opt { return hdr("Authorization", "Bearer "+tok) }

func TestBearerTokenAuth(t *testing.T) {
	e := newEnv(t)
	e.user("ann@example.com", pw)
	tok := e.token("ann@example.com")

	// No cookie, and no Origin header at all (a client that is not a same-origin page): works.
	if w := e.do("GET", "/api/me", nil, bearer(tok)); w.Code != 200 || w.json()["email"] != "ann@example.com" {
		t.Fatalf("me: %d %s", w.Code, w.Body)
	}
	noOrigin := []opt{bearer(tok), delHdr("Origin")}
	w := e.do("POST", "/api/plans", map[string]any{"name": "Via token", "blob": map[string]any{"a": 1}}, noOrigin...)
	if w.Code != 201 {
		t.Fatalf("create with a token and no Origin: %d %s", w.Code, w.Body)
	}
	id := w.json()["id"].(string)
	// A foreign Origin is fine too: the browser's CORS check, not this header, decides who may read the reply.
	if w := e.do("PUT", "/api/plans/"+id, map[string]any{"blob": map[string]any{"a": 2}}, bearer(tok), hdr("Origin", "null"), hdr("If-Match", `"1"`)); w.Code != 200 {
		t.Errorf("save with a token from a file page: %d %s", w.Code, w.Body)
	}
	// ...but the JSON content type is still required.
	if w := e.do("POST", "/api/plans", `{}`, bearer(tok), hdr("Content-Type", "text/plain")); w.Code != 415 {
		t.Errorf("text/plain with a token: %d", w.Code)
	}
	// Optimistic locking applies to tokens as it does to sessions.
	if w := e.do("PUT", "/api/plans/"+id, map[string]any{"blob": map[string]any{}}, bearer(tok), hdr("If-Match", `"1"`)); w.Code != 409 {
		t.Errorf("stale save with a token: %d", w.Code)
	}
}

func TestBearerTokenRefusals(t *testing.T) {
	e := newEnv(t)
	ann := e.user("ann@example.com", pw)
	e.user("bob@example.com", pw)
	tok := e.token("ann@example.com")
	cookie := e.login("bob@example.com", pw)

	revokedID, revoked, _ := e.st.CreateAPIToken(context.Background(), ann.ID, "old", 0)
	e.st.RevokeAPIToken(context.Background(), revokedID)
	_, expiring, _ := e.st.CreateAPIToken(context.Background(), ann.ID, "short", time.Hour)
	e.clk.Add(2 * time.Hour)

	tests := []struct {
		name string
		opts []opt
	}{
		{"garbage token", []opt{hdr("Authorization", "Bearer pp_nonsense")}},
		{"empty bearer", []opt{hdr("Authorization", "Bearer ")}},
		{"revoked token", []opt{bearer(revoked)}},
		{"expired token", []opt{bearer(expiring)}},
		{"wrong scheme", []opt{hdr("Authorization", "Basic YTpi")}},
		{"a session cookie value used as a token", []opt{bearer(cookie.Value)}},
		// A bad token must not fall back to a valid cookie: that would let a cookie ride on a request
		// whose Origin check was skipped because it carried an Authorization header.
		{"bad token with a good cookie", []opt{hdr("Authorization", "Bearer pp_nonsense"), session(cookie)}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if w := e.do("GET", "/api/me", nil, tc.opts...); w.Code != 401 {
				t.Errorf("%d %s", w.Code, w.Body)
			}
		})
	}
	_ = tok
	// A valid token wins over a cookie: the request acts as the token's user.
	if w := e.do("GET", "/api/me", nil, bearer(tok), session(cookie)); w.json()["email"] != "ann@example.com" {
		t.Errorf("token and cookie together: %s", w.Body)
	}
}

func TestBearerDoesNotExemptTheAuthEndpoints(t *testing.T) {
	e := newEnv(t)
	e.user("ann@example.com", pw)
	tok := e.token("ann@example.com")
	// Login and logout stay cookie-only: a bearer header does not switch off their Origin check.
	w := e.do("POST", "/api/auth/login", map[string]string{"email": "ann@example.com", "password": pw}, bearer(tok), hdr("Origin", "https://evil.example.com"))
	if w.Code != 403 || w.errCode() != "bad_origin" {
		t.Errorf("login with a bearer header and a foreign Origin: %d %s", w.Code, w.Body)
	}
	if w := e.do("POST", "/api/auth/logout", nil, bearer(tok), hdr("Origin", "https://evil.example.com")); w.Code != 403 {
		t.Errorf("logout: %d", w.Code)
	}
	// And a bearer token with no cookie cannot log anything out or mint a session.
	if w := e.do("POST", "/api/auth/logout", nil, bearer(tok)); w.cookie() != nil && w.cookie().MaxAge > 0 {
		t.Error("logout issued a cookie")
	}
}

func TestTokenSeesOnlyItsOwnUsersPlans(t *testing.T) {
	e := newEnv(t)
	e.user("ann@example.com", pw)
	e.user("bob@example.com", pw)
	at, bt := e.token("ann@example.com"), e.token("bob@example.com")
	id := e.do("POST", "/api/plans", map[string]any{"name": "Ann's", "blob": map[string]any{}}, bearer(at)).json()["id"].(string)
	if w := e.do("GET", "/api/plans/"+id, nil, bearer(bt)); w.Code != 404 {
		t.Errorf("another user's token read the plan: %d", w.Code)
	}
	if l := e.do("GET", "/api/plans", nil, bearer(bt)); len(l.json()["plans"].([]any)) != 0 {
		t.Errorf("%s", l.Body)
	}
}

func TestCORS(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.CORSOrigins = []string{"null", "http://localhost:8000"} })
	e.user("ann@example.com", pw)
	tok := e.token("ann@example.com")

	preflight := func(origin string) resp {
		return e.do("OPTIONS", "/api/plans/abc", nil, hdr("Origin", origin), hdr("Access-Control-Request-Method", "PUT"),
			hdr("Access-Control-Request-Headers", "authorization,content-type,if-match"))
	}
	for _, origin := range []string{"null", "http://localhost:8000"} {
		w := preflight(origin)
		h := w.Header()
		if w.Code != 204 || h.Get("Access-Control-Allow-Origin") != origin ||
			!strings.Contains(h.Get("Access-Control-Allow-Headers"), "If-Match") || !strings.Contains(h.Get("Access-Control-Allow-Headers"), "Authorization") ||
			!strings.Contains(h.Get("Access-Control-Allow-Methods"), "PUT") || h.Get("Access-Control-Max-Age") == "" {
			t.Errorf("preflight from %s: %d %v", origin, w.Code, h)
		}
		if h.Get("Access-Control-Allow-Credentials") != "" {
			t.Error("credentials are allowed cross-origin: cookies could ride along")
		}
	}
	for _, origin := range []string{"https://evil.example.com", "http://localhost:8001", "https://plan.example.com"} {
		if w := preflight(origin); w.Header().Get("Access-Control-Allow-Origin") != "" || w.Code == 204 {
			t.Errorf("preflight from %s was allowed: %d %v", origin, w.Code, w.Header())
		}
	}
	// Chrome's local-network preflight (a public page calling a local server) is answered for allowed origins only.
	if w := e.do("OPTIONS", "/api/me", nil, hdr("Origin", "null"), hdr("Access-Control-Request-Method", "GET"), hdr("Access-Control-Request-Private-Network", "true")); w.Header().Get("Access-Control-Allow-Private-Network") != "true" {
		t.Errorf("local-network preflight not answered: %v", w.Header())
	}
	if w := e.do("OPTIONS", "/api/me", nil, hdr("Origin", "https://evil.example.com"), hdr("Access-Control-Request-Method", "GET"), hdr("Access-Control-Request-Private-Network", "true")); w.Header().Get("Access-Control-Allow-Private-Network") != "" {
		t.Error("local-network preflight answered for a disallowed origin")
	}
	if w := e.do("OPTIONS", "/api/me", nil, hdr("Origin", "null"), hdr("Access-Control-Request-Method", "GET")); w.Header().Get("Access-Control-Allow-Private-Network") != "" {
		t.Error("Allow-Private-Network sent without being asked")
	}
	// A real request from an allowed origin gets the headers and can read ETag.
	w := e.do("GET", "/api/me", nil, bearer(tok), hdr("Origin", "null"))
	if w.Code != 200 || w.Header().Get("Access-Control-Allow-Origin") != "null" || !strings.Contains(w.Header().Get("Access-Control-Expose-Headers"), "ETag") || !strings.Contains(w.Header().Get("Vary"), "Origin") {
		t.Errorf("%d %v", w.Code, w.Header())
	}
	// Errors carry them too, or the page could not read a 401 or 409.
	if w := e.do("GET", "/api/me", nil, hdr("Origin", "null")); w.Code != 401 || w.Header().Get("Access-Control-Allow-Origin") != "null" {
		t.Errorf("%d %v", w.Code, w.Header())
	}
	// A disallowed origin gets no CORS headers, even with a valid token (the browser then blocks the read).
	if w := e.do("GET", "/api/me", nil, bearer(tok), hdr("Origin", "https://evil.example.com")); w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Error("CORS header sent to a disallowed origin")
	}
}

func TestCORSOffByDefault(t *testing.T) {
	e := newEnv(t)
	w := e.do("OPTIONS", "/api/me", nil, hdr("Origin", "null"), hdr("Access-Control-Request-Method", "GET"))
	if w.Header().Get("Access-Control-Allow-Origin") != "" || w.Code == 204 {
		t.Errorf("%d %v", w.Code, w.Header())
	}
}

func TestViaTokenIsReported(t *testing.T) {
	e := newEnv(t)
	e.user("ann@example.com", pw)
	tok := e.token("ann@example.com")
	cookie := e.login("ann@example.com", pw)
	var got []bool
	h := middleware.Auth(e.st, e.srv.Log)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = append(got, middleware.ViaToken(r.Context())) }))
	for _, mk := range []func(*http.Request){func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+tok) }, func(r *http.Request) { r.AddCookie(cookie) }} {
		r := httptest.NewRequest("GET", "/", nil)
		mk(r)
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	if len(got) != 2 || !got[0] || got[1] {
		t.Errorf("ViaToken = %v, want [true false]", got)
	}
}

func TestRenamePlanEndpoint(t *testing.T) {
	e := newEnv(t)
	owner := e.user("owner@example.com", pw)
	editor, viewer := e.user("editor@example.com", pw), e.user("viewer@example.com", pw)
	e.user("stranger@example.com", pw)
	oc, ec, vc, sc := e.login("owner@example.com", pw), e.login("editor@example.com", pw), e.login("viewer@example.com", pw), e.login("stranger@example.com", pw)
	_ = owner
	id := e.createPlan(oc, "Original", map[string]any{"a": 1}).json()["id"].(string)
	e.st.SetAccess(context.Background(), id, editor.ID, store.RoleEdit)
	e.st.SetAccess(context.Background(), id, viewer.ID, store.RoleView)
	rename := func(c *http.Cookie, name any, opts ...opt) resp {
		return e.do("PATCH", "/api/plans/"+id, map[string]any{"name": name}, append([]opt{session(c)}, opts...)...)
	}

	tests := []struct {
		who  string
		c    *http.Cookie
		want int
	}{{"owner", oc, 200}, {"editor", ec, 200}, {"viewer", vc, 403}, {"stranger", sc, 404}, {"anonymous", nil, 401}}
	for _, tc := range tests {
		t.Run(tc.who, func(t *testing.T) {
			w := rename(tc.c, "By "+tc.who)
			if w.Code != tc.want {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if w.Code == 200 && (w.json()["name"] != "By "+tc.who || w.json()["version"] != float64(1) || w.Header().Get("ETag") != "") {
				t.Errorf("%s", w.Body)
			}
		})
	}
	if g := e.do("GET", "/api/plans/"+id, nil, session(oc)); g.json()["name"] != "By editor" || g.json()["version"] != float64(1) {
		t.Errorf("after: %s", g.Body)
	}
	if l := e.do("GET", "/api/plans", nil, session(vc)); l.json()["plans"].([]any)[0].(map[string]any)["name"] != "By editor" {
		t.Errorf("the list shows a stale name: %s", l.Body)
	}

	// Same 404 for a stranger as for a plan that does not exist, even with a bad body.
	stranger := e.do("PATCH", "/api/plans/"+id, map[string]any{"name": ""}, session(sc))
	missing := e.do("PATCH", "/api/plans/AAAAAAAAAAAAAAAAAAAAAA", map[string]any{"name": ""}, session(sc))
	if stranger.Code != 404 || stranger.Body.String() != missing.Body.String() {
		t.Errorf("a stranger can tell the plan exists: %d %s / %d %s", stranger.Code, stranger.Body, missing.Code, missing.Body)
	}

	for name, body := range map[string]any{"empty": "", "blank": "   ", "too long": strings.Repeat("x", 201), "control char": "a\u0007b", "newline": "a\nb"} {
		if w := rename(oc, body); w.Code != 422 || w.errCode() != "invalid_name" {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if w := e.do("PATCH", "/api/plans/"+id, `{"name":"x","owner":"me"}`, session(oc)); w.Code != 400 {
		t.Errorf("unknown field: %d", w.Code)
	}
	if w := e.do("PATCH", "/api/plans/"+id, `{}`, session(oc)); w.Code != 422 {
		t.Errorf("missing name: %d", w.Code)
	}
	if w := rename(oc, "  Trimmed  "); w.json()["name"] != "Trimmed" {
		t.Errorf("not trimmed: %s", w.Body)
	}
	if w := rename(oc, "Hello <b>&"); w.json()["name"] != "Hello <b>&" {
		t.Errorf("stored text altered: %s", w.Body)
	}
	// CSRF and tokens apply as on every other write.
	if w := rename(oc, "x", hdr("Origin", "https://evil.example.com")); w.Code != 403 {
		t.Errorf("foreign origin: %d", w.Code)
	}
	if w := rename(oc, "x", hdr("Content-Type", "text/plain")); w.Code != 415 {
		t.Errorf("content type: %d", w.Code)
	}
	tok := e.token("editor@example.com")
	if w := e.do("PATCH", "/api/plans/"+id, map[string]any{"name": "Via token"}, bearer(tok), delHdr("Origin")); w.Code != 200 || w.json()["name"] != "Via token" {
		t.Errorf("token: %d %s", w.Code, w.Body)
	}
	// A rename does not disturb saving: If-Match is about the content version only.
	if w := e.do("PUT", "/api/plans/"+id, map[string]any{"blob": map[string]any{"a": 2}}, session(oc), hdr("If-Match", `"1"`)); w.Code != 200 {
		t.Errorf("save after rename: %d %s", w.Code, w.Body)
	}
}
