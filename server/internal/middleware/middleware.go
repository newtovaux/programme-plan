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

// CSRF requires, on every request that is not GET, HEAD or OPTIONS, an Origin equal to appOrigin and a JSON
// Content-Type. A cross-site form or fetch cannot send both (the Content-Type would need a CORS preflight,
// which this server never grants).
func CSRF(appOrigin string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
			default:
				if r.Header.Get("Origin") != appOrigin {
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

type SessionLookup interface {
	LookupSession(ctx context.Context, token string) (store.User, store.Session, error)
}

// Auth requires a valid session cookie and puts the user in the request context.
func Auth(sessions SessionLookup, log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c, err := r.Cookie(SessionCookie)
			if err != nil || c.Value == "" {
				WriteError(w, http.StatusUnauthorized, "unauthenticated", "sign in first")
				return
			}
			u, sess, err := sessions.LookupSession(r.Context(), c.Value)
			if err != nil {
				if !errors.Is(err, store.ErrNotFound) {
					log.Error("session lookup", "err", err)
					WriteError(w, http.StatusInternalServerError, "internal", "something went wrong")
					return
				}
				WriteError(w, http.StatusUnauthorized, "unauthenticated", "your session has ended, sign in again")
				return
			}
			ctx := context.WithValue(r.Context(), keyUser, u)
			ctx = context.WithValue(ctx, keySession, sess)
			if info, ok := r.Context().Value(keyInfo).(*reqInfo); ok {
				info.userID = u.ID
			}
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// UserFrom returns the signed-in user; only valid behind Auth.
func UserFrom(ctx context.Context) store.User { u, _ := ctx.Value(keyUser).(store.User); return u }

// SessionFrom returns the current session; only valid behind Auth.
func SessionFrom(ctx context.Context) store.Session {
	s, _ := ctx.Value(keySession).(store.Session)
	return s
}
