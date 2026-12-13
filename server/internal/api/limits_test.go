package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func from(ip string) opt { return func(r *http.Request) { r.RemoteAddr = ip + ":4321" } }

func (e *env) try(ip, email, password string) resp {
	return e.do("POST", "/api/auth/login", map[string]string{"email": email, "password": password}, from(ip))
}

func limited(e *env) *env {
	e.srv.Limits.SetClock(e.clk.Now)
	return e
}

func TestLoginLocksOutAfterRepeatedFailures(t *testing.T) {
	e := limited(newEnv(t))
	e.user("ann@example.com", pw)
	for i := 1; i <= 5; i++ {
		if w := e.try("198.51.100.1", "ann@example.com", "wrong"); w.Code != 401 {
			t.Fatalf("attempt %d: %d", i, w.Code)
		}
	}
	// Locked: even the right password is refused, and the client is told when to come back.
	w := e.try("198.51.100.1", "ann@example.com", pw)
	if w.Code != 429 || w.errCode() != "rate_limited" || w.Header().Get("Retry-After") != "30" || w.cookie() != nil {
		t.Fatalf("locked login: %d %s %v", w.Code, w.Body, w.Header())
	}
	if secs := w.json()["error"].(map[string]any)["retry_after_seconds"]; secs != float64(30) {
		t.Errorf("retry_after_seconds = %v", secs)
	}
	// Someone else is not locked out of the same account by this address.
	if w := e.try("198.51.100.2", "ann@example.com", pw); w.Code != 200 {
		t.Errorf("other address: %d %s", w.Code, w.Body)
	}
	e.clk.Add(31 * time.Second)
	if w := e.try("198.51.100.1", "ann@example.com", pw); w.Code != 200 {
		t.Errorf("after the wait: %d %s", w.Code, w.Body)
	}
}

func TestLockoutIsTheSameForUnknownAccounts(t *testing.T) {
	e := limited(newEnv(t))
	var codes [2][]int
	e.user("ann@example.com", pw)
	for n, email := range []string{"ann@example.com", "nobody@example.com"} {
		for i := 0; i < 7; i++ {
			codes[n] = append(codes[n], e.try(fmt.Sprintf("198.51.100.%d", 10+n), email, "wrong").Code)
		}
	}
	if fmt.Sprint(codes[0]) != fmt.Sprint(codes[1]) || codes[0][5] != 429 {
		t.Errorf("real %v vs unknown %v: lockouts must not reveal accounts", codes[0], codes[1])
	}
}

func TestSuccessResetsTheCounter(t *testing.T) {
	e := limited(newEnv(t))
	e.user("ann@example.com", pw)
	for round := 0; round < 3; round++ {
		for i := 0; i < 4; i++ {
			e.try("198.51.100.1", "ann@example.com", "wrong")
		}
		if w := e.try("198.51.100.1", "ann@example.com", pw); w.Code != 200 {
			t.Fatalf("round %d: %d", round, w.Code)
		}
	}
}

func TestLockoutGrows(t *testing.T) {
	e := limited(newEnv(t))
	e.user("ann@example.com", pw)
	for i := 0; i < 5; i++ {
		e.try("198.51.100.1", "ann@example.com", "wrong")
	}
	e.clk.Add(31 * time.Second)
	// The next wrong guess after the first block ends earns a longer one.
	e.try("198.51.100.1", "ann@example.com", "wrong")
	if w := e.try("198.51.100.1", "ann@example.com", pw); w.Code != 429 || w.Header().Get("Retry-After") != "60" {
		t.Errorf("%d retry-after %q", w.Code, w.Header().Get("Retry-After"))
	}
}

func TestPasswordSprayingFromOneAddressIsStopped(t *testing.T) {
	e := limited(newEnv(t))
	e.user("ann@example.com", pw)
	for i := 0; i < 20; i++ {
		e.try("198.51.100.1", fmt.Sprintf("user%d@example.com", i), "wrong")
	}
	if w := e.try("198.51.100.1", "ann@example.com", pw); w.Code != 429 {
		t.Errorf("an address that failed 20 times was let in: %d", w.Code)
	}
	if w := e.try("198.51.100.9", "ann@example.com", pw); w.Code != 200 {
		t.Errorf("an unrelated address: %d", w.Code)
	}
}

func TestDistributedGuessingAtOneAccountIsStopped(t *testing.T) {
	e := limited(newEnv(t))
	e.user("ann@example.com", pw)
	for i := 0; i < 50; i++ {
		e.try(fmt.Sprintf("203.0.113.%d", i+1), "ann@example.com", "wrong")
	}
	if w := e.try("198.51.100.9", "ann@example.com", pw); w.Code != 429 {
		t.Errorf("account under distributed attack accepted a login: %d", w.Code)
	}
	if w := e.try("198.51.100.9", "bob@example.com", "x"); w.Code != 401 {
		t.Errorf("other accounts must be unaffected: %d", w.Code)
	}
	e.clk.Add(61 * time.Second)
	if w := e.try("198.51.100.9", "ann@example.com", pw); w.Code != 200 {
		t.Errorf("after the wait: %d", w.Code)
	}
}

func TestBadTokensAreThrottled(t *testing.T) {
	e := limited(newEnv(t))
	e.user("ann@example.com", pw)
	good := e.token("ann@example.com")
	bad := func(ip string) resp {
		return e.do("GET", "/api/me", nil, hdr("Authorization", "Bearer pp_nope"), from(ip))
	}
	for i := 0; i < 20; i++ {
		if w := bad("198.51.100.1"); w.Code != 401 {
			t.Fatalf("attempt %d: %d", i+1, w.Code)
		}
	}
	w := e.do("GET", "/api/me", nil, hdr("Authorization", "Bearer "+good), from("198.51.100.1"))
	if w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Errorf("blocked address: %d %v", w.Code, w.Header())
	}
	if w := e.do("GET", "/api/me", nil, hdr("Authorization", "Bearer "+good), from("198.51.100.2")); w.Code != 200 {
		t.Errorf("another address: %d", w.Code)
	}
	// Cookies are not affected: a browser session still works from the blocked address.
	cookie := e.login("ann@example.com", pw)
	if w := e.do("GET", "/api/me", nil, session(cookie), from("198.51.100.1")); w.Code != 200 {
		t.Errorf("cookie from blocked address: %d", w.Code)
	}
	e.clk.Add(31 * time.Second)
	if w := e.do("GET", "/api/me", nil, hdr("Authorization", "Bearer "+good), from("198.51.100.1")); w.Code != 200 {
		t.Errorf("after the wait: %d", w.Code)
	}
}

func TestLockoutsAreAudited(t *testing.T) {
	e := limited(newEnv(t))
	e.user("ann@example.com", pw)
	for i := 0; i < 6; i++ {
		e.try("198.51.100.1", "ann@example.com", "wrong")
	}
	dump, err := e.st.AuditDump(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"login.locked", "login.throttled"} {
		if !strings.Contains(dump, want) {
			t.Errorf("audit log has no %s event", want)
		}
	}
}

func TestServesTheAppAtRootOnly(t *testing.T) {
	e := newEnv(t)
	for _, p := range []string{"/", "/programme-plan.html"} {
		w := e.do("GET", p, nil)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "<title>") || !strings.Contains(w.Header().Get("Content-Security-Policy"), "script-src 'sha256-") {
			t.Errorf("%s: %d %v", p, w.Code, w.Header())
		}
	}
	for _, p := range []string{"/other", "/index.html", "/api"} {
		if w := e.do("GET", p, nil); w.Code != 404 || w.errCode() != "not_found" {
			t.Errorf("%s: %d %s", p, w.Code, w.Body)
		}
	}
	if w := e.do("POST", "/", nil); w.Code == 200 {
		t.Errorf("POST / served the app")
	}
	// API responses keep the locked-down policy.
	if csp := e.do("GET", "/healthz", nil).Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") || strings.Contains(csp, "script-src") {
		t.Errorf("API CSP: %q", csp)
	}
}
