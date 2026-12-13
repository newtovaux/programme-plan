// Package api holds the HTTP handlers and routing.
package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/newtovaux/planserver/internal/auth"
	"github.com/newtovaux/planserver/internal/config"
	"github.com/newtovaux/planserver/internal/middleware"
	"github.com/newtovaux/planserver/internal/store"
	"github.com/newtovaux/planserver/internal/web"
)

// Server wires the store, config and logger to the HTTP handlers.
type Server struct {
	Cfg   config.Config
	Store *store.Store
	Log   *slog.Logger

	// PasswordParams are the argon2id settings for new hashes (tests lower them to run fast).
	PasswordParams auth.Params

	// ValidateBlob checks a plan before it is stored. The default only requires a JSON object.
	// This is the place to add schema validation later.
	ValidateBlob func(json.RawMessage) error

	// Limits throttle repeated failures. New sets sensible defaults; tests may replace or re-clock them.
	Limits Limits

	dummyHash string // verified against when the email is unknown, so login timing does not reveal accounts
}

func New(cfg config.Config, st *store.Store, log *slog.Logger) (*Server, error) {
	s := &Server{Cfg: cfg, Store: st, Log: log, PasswordParams: auth.DefaultParams, ValidateBlob: RequireJSONObject, Limits: NewLimits()}
	return s, s.initDummy()
}

func (s *Server) initDummy() error {
	tok, err := auth.NewToken()
	if err != nil {
		return err
	}
	s.dummyHash, err = auth.Hash(tok, s.PasswordParams)
	return err
}

// SetPasswordParams changes the hashing cost and rebuilds the dummy hash to match.
func (s *Server) SetPasswordParams(p auth.Params) error {
	s.PasswordParams = p
	return s.initDummy()
}

const (
	smallBody    = 16 << 10 // every body that is not a plan
	planOverhead = 64 << 10 // room for name, note and JSON framing around a plan blob
)

// Handler returns the full HTTP handler with all middleware applied.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	authed := func(h http.HandlerFunc) http.Handler {
		return middleware.AuthGuarded(s.Store, s.Log, s.Limits.Token, s.Cfg.TrustProxy)(h)
	}

	mux.HandleFunc("GET /healthz", s.health)

	// The app itself, so it and the API can share one origin. Every other path stays a JSON 404.
	app := web.New()
	mux.Handle("GET /{$}", app)
	mux.Handle("GET /programme-plan.html", app)

	mux.HandleFunc("POST /api/auth/login", s.login)
	mux.Handle("POST /api/auth/logout", authed(s.logout))
	mux.Handle("GET /api/me", authed(s.me))

	mux.Handle("GET /api/plans", authed(s.listPlans))
	mux.Handle("POST /api/plans", authed(s.createPlan))
	mux.Handle("GET /api/plans/{id}", authed(s.getPlan))
	mux.Handle("PUT /api/plans/{id}", authed(s.savePlan))
	mux.Handle("PATCH /api/plans/{id}", authed(s.renamePlan))
	mux.Handle("GET /api/plans/{id}/versions", authed(s.listVersions))
	mux.Handle("GET /api/plans/{id}/versions/{v}", authed(s.getVersion))

	return middleware.Chain(mux,
		middleware.SecurityHeaders,
		middleware.Logger(s.Log, s.Cfg.TrustProxy),
		middleware.CORS(s.Cfg.CORSOrigins),
		middleware.Recover(s.Log),
		middleware.CSRF(s.Cfg.AppOrigin),
	)
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.Ping(r.Context()); err != nil {
		s.Log.Error("health check", "err", err)
		middleware.WriteError(w, http.StatusServiceUnavailable, "unavailable", "the database is not reachable")
		return
	}
	middleware.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ---- helpers ----

func fail(w http.ResponseWriter, status int, code, msg string) {
	middleware.WriteError(w, status, code, msg)
}

func (s *Server) internal(w http.ResponseWriter, r *http.Request, err error) {
	s.Log.Error("internal error", "method", r.Method, "path", r.URL.Path, "err", err)
	fail(w, http.StatusInternalServerError, "internal", "something went wrong")
}

// decode reads one JSON object from the body, refusing unknown fields, trailing data and bodies over limit.
// It reports the problem to the client itself and returns false.
func decode(w http.ResponseWriter, r *http.Request, limit int64, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	err := dec.Decode(dst)
	if err == nil {
		if _, err2 := dec.Token(); err2 != io.EOF {
			err = errors.New("unexpected data after the JSON object")
		}
	}
	if err == nil {
		return true
	}
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		fail(w, http.StatusRequestEntityTooLarge, "too_large", "the request body is too large")
	} else {
		fail(w, http.StatusBadRequest, "bad_json", "the request body is not valid for this endpoint: "+err.Error())
	}
	return false
}

// RequireJSONObject is the default blob check: the plan must be a well-formed JSON object.
func RequireJSONObject(b json.RawMessage) error {
	t := bytes.TrimSpace(b)
	if len(t) == 0 || t[0] != '{' || !json.Valid(t) {
		return errors.New("the plan must be a JSON object")
	}
	return nil
}

// cleanText trims and checks a short human-entered string: no control characters, 1..max characters.
func cleanText(s string, max int, required bool) (string, bool) {
	s = strings.TrimSpace(s)
	n := utf8.RuneCountInString(s)
	if (required && n == 0) || n > max || !utf8.ValidString(s) {
		return "", false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	return s, true
}

func tsFmt(t time.Time) string { return t.UTC().Format(time.RFC3339) }
