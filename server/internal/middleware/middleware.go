package middleware

import (
	"context"
	"errors"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/newtovaux/planserver/internal/store"
)

// Chain wraps h so that the first middleware listed is outermost.
func Chain(h http.Handler, mws ...func(http.Handler) http.Handler) http.Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}

// recorder remembers the status and bytes written, and can replace the router's plain-text 404 and 405.
type recorder struct {
	http.ResponseWriter
	status      int
	bytes       int
	wroteHeader bool
	swallow     bool
}

func (r *recorder) WriteHeader(code int) {
	if r.wroteHeader {
		return
	}
	r.wroteHeader, r.status = true, code
	// The mux answers unknown paths and wrong methods in plain text; every response here must be JSON.
	if (code == http.StatusNotFound || code == http.StatusMethodNotAllowed) && !strings.HasPrefix(r.Header().Get("Content-Type"), "application/json") {
		r.swallow = true
		msg, c := "no such endpoint", "not_found"
		if code == http.StatusMethodNotAllowed {
			msg, c = "that method is not allowed here", "method_not_allowed"
		}
		r.Header().Del("Content-Length")
		r.Header().Set("Content-Type", "application/json; charset=utf-8")
		r.ResponseWriter.WriteHeader(code)
		n, _ := r.ResponseWriter.Write([]byte(`{"error":{"code":"` + c + `","message":"` + msg + `"}}` + "\n"))
		r.bytes += n
		return
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	if r.swallow {
		return len(b), nil
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += n
	return n, err
}

func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// reqInfo lets inner middleware report the signed-in user to the access logger that wraps them.
type reqInfo struct{ userID string }

type ctxKey int

const (
	keyInfo ctxKey = iota
	keyUser
	keySession
	keyViaToken
)

// Recover turns a panic into a 500 without leaking details; the stack goes to the log only.
func Recover(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if v := recover(); v != nil {
					if v == http.ErrAbortHandler {
						panic(v)
					}
					log.Error("panic", "path", r.URL.Path, "panic", v, "stack", string(debug.Stack()))
					WriteError(w, http.StatusInternalServerError, "internal", "something went wrong")
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// SecurityHeaders sets the headers every response carries.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

// Logger writes one structured line per request. It logs the path but never the query, headers, cookies or bodies.
func Logger(log *slog.Logger, trustProxy bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &recorder{ResponseWriter: w, status: http.StatusOK}
			info := &reqInfo{}
			next.ServeHTTP(rec, r.WithContext(context.WithValue(r.Context(), keyInfo, info)))
			log.Info("request", "method", r.Method, "path", r.URL.Path, "status", rec.status, "bytes", rec.bytes,
				"ms", time.Since(start).Milliseconds(), "ip", ClientIP(r, trustProxy), "user", info.userID)
		})
	}
}

// ClientIP returns the caller's address. Behind a trusted proxy it is the last X-Forwarded-For entry: the one
// the proxy itself appended, which is the only one a client cannot forge.
func ClientIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			if ip := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); ip != nil {
				return ip.String()
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func isBearer(r *http.Request) bool {
	h := r.Header.Get("Authorization")
	return len(h) > 7 && strings.EqualFold(h[:7], "Bearer ")
}

// CSRF requires, on every request that is not GET, HEAD or OPTIONS, an Origin equal to appOrigin and a JSON
// Content-Type. A cross-site form or fetch cannot send both (the Content-Type would need a CORS preflight,
// which this server never grants).
func CSRF(appOrigin string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
			default:
				// A request carrying a bearer token is not ambient-credential (cookie) traffic, so it cannot be
				// forged cross-site: the browser will not add the header on its own. The auth endpoints stay
				// cookie-only and keep the check.
				if !(isBearer(r) && !strings.HasPrefix(r.URL.Path, "/api/auth/")) && r.Header.Get("Origin") != appOrigin {
					WriteError(w, http.StatusForbidden, "bad_origin", "the Origin header does not match this app")
					return
				}
				mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
				if err != nil || mt != "application/json" {
					WriteError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "send Content-Type: application/json")
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// SessionCookie is the session cookie's name. The __Host- prefix makes browsers insist on Secure, Path=/ and no Domain.
const SessionCookie = "__Host-session"

// Credentials resolves cookie sessions and API tokens to users.
type Credentials interface {
	LookupSession(ctx context.Context, token string) (store.User, store.Session, error)
	LookupAPIToken(ctx context.Context, token string) (store.User, error)
}

// Guard throttles repeated failures. Auth consults it for bad bearer tokens, keyed by client address.
type Guard interface {
	Blocked(key string) (time.Duration, bool)
	Fail(key string) (time.Duration, bool)
}

// Auth requires a signed-in user. An Authorization: Bearer API token is used if one is sent (and then the
// cookie is ignored, even when the token is bad); otherwise the session cookie.
func Auth(creds Credentials, log *slog.Logger) func(http.Handler) http.Handler {
	return AuthGuarded(creds, log, nil, false)
}

// AuthGuarded is Auth plus a guard on bad bearer tokens: a client address that keeps presenting tokens that are
// not valid is answered 429 (with Retry-After) before the token is even looked up. A nil guard turns this off.
func AuthGuarded(creds Credentials, log *slog.Logger, guard Guard, trustProxy bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var (
				u        store.User
				sess     store.Session
				viaToken bool
				err      error
			)
			if h := r.Header.Get("Authorization"); h != "" {
				if !isBearer(r) {
					WriteError(w, http.StatusUnauthorized, "invalid_token", "send Authorization: Bearer <token>")
					return
				}
				viaToken = true
				if guard != nil {
					if wait, blocked := guard.Blocked("token:" + ClientIP(r, trustProxy)); blocked {
						TooManyRequests(w, wait)
						return
					}
				}
				u, err = creds.LookupAPIToken(r.Context(), strings.TrimSpace(h[7:]))
			} else {
				c, cerr := r.Cookie(SessionCookie)
				if cerr != nil || c.Value == "" {
					WriteError(w, http.StatusUnauthorized, "unauthenticated", "sign in first")
					return
				}
				u, sess, err = creds.LookupSession(r.Context(), c.Value)
			}
			if err != nil {
				if !errors.Is(err, store.ErrNotFound) {
					log.Error("credential lookup", "err", err)
					WriteError(w, http.StatusInternalServerError, "internal", "something went wrong")
					return
				}
				if viaToken {
					if guard != nil {
						guard.Fail("token:" + ClientIP(r, trustProxy))
					}
					WriteError(w, http.StatusUnauthorized, "invalid_token", "that token is not valid: it may have been revoked or have expired")
				} else {
					WriteError(w, http.StatusUnauthorized, "unauthenticated", "your session has ended, sign in again")
				}
				return
			}
			ctx := context.WithValue(r.Context(), keyUser, u)
			ctx = context.WithValue(ctx, keySession, sess)
			ctx = context.WithValue(ctx, keyViaToken, viaToken)
			if info, ok := r.Context().Value(keyInfo).(*reqInfo); ok {
				info.userID = u.ID
			}
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// ViaToken reports whether the request was authenticated with an API token rather than a browser session.
// Account-security endpoints (passwords, passkeys) must require a session and refuse tokens.
func ViaToken(ctx context.Context) bool { v, _ := ctx.Value(keyViaToken).(bool); return v }

// UserFrom returns the signed-in user; only valid behind Auth.
func UserFrom(ctx context.Context) store.User { u, _ := ctx.Value(keyUser).(store.User); return u }

// SessionFrom returns the current session; only valid behind Auth.
func SessionFrom(ctx context.Context) store.Session {
	s, _ := ctx.Value(keySession).(store.Session)
	return s
}

// CORS lets the listed origins call the API from a browser. It never sends Access-Control-Allow-Credentials,
// so cookies are never attached to cross-origin calls: those must use a bearer token. Use "null" to allow pages
// opened from a file (their Origin is the string "null"). With no origins listed it does nothing.
func CORS(allowed []string) func(http.Handler) http.Handler {
	set := map[string]bool{}
	for _, o := range allowed {
		set[o] = true
	}
	return func(next http.Handler) http.Handler {
		if len(set) == 0 {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Add("Vary", "Origin")
			if origin := r.Header.Get("Origin"); origin != "" && set[origin] {
				h.Set("Access-Control-Allow-Origin", origin)
				h.Set("Access-Control-Expose-Headers", "ETag, Location, Retry-After")
				if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
					h.Add("Vary", "Access-Control-Request-Method")
					h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE")
					h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, If-Match")
					h.Set("Access-Control-Max-Age", "600")
					// A public page calling a server on a private or local address (https page, localhost API)
					// triggers Chrome's local-network preflight, which wants this answer. The origin is already
					// on the allow-list, so agreeing changes nothing for anyone else.
					if r.Header.Get("Access-Control-Request-Private-Network") == "true" {
						h.Set("Access-Control-Allow-Private-Network", "true")
					}
					w.WriteHeader(http.StatusNoContent)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
