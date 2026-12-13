package api

import (
	"net/http"
	"time"

	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/newtovaux/planserver/internal/auth"
	"github.com/newtovaux/planserver/internal/middleware"
	"github.com/newtovaux/planserver/internal/store"
)

type userJSON struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	HasPassword bool   `json:"has_password"`
	CreatedAt   string `json:"created_at"`
}

func toUserJSON(u store.User) userJSON {
	return userJSON{u.ID, u.Email, u.DisplayName, u.HasPassword(), tsFmt(u.CreatedAt)}
}

func (s *Server) setSessionCookie(w http.ResponseWriter, token string, sess store.Session) {
	http.SetCookie(w, &http.Cookie{
		Name: middleware.SessionCookie, Value: token, Path: "/",
		Expires: sess.ExpiresAt, MaxAge: int(time.Until(sess.ExpiresAt).Seconds()),
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}

func clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: middleware.SessionCookie, Value: "", Path: "/", MaxAge: -1,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
}

// emailTag identifies an attempted email in the audit log without storing it, so the log cannot be used to learn accounts.
func emailTag(email string) string {
	h := sha256.Sum256([]byte(store.NormalizeEmail(email)))
	return hex.EncodeToString(h[:6])
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !decode(w, r, smallBody, &in) {
		return
	}
	ip := middleware.ClientIP(r, s.Cfg.TrustProxy)
	tag := emailTag(in.Email)
	keys := loginKeys{ip: "ip:" + ip, pair: "pair:" + ip + "|" + tag, acct: "acct:" + tag}
	if wait, blocked := s.Limits.loginBlocked(keys); blocked {
		s.Store.Audit(r.Context(), "", "", "login.throttled", map[string]string{"email_tag": tag})
		middleware.TooManyRequests(w, wait)
		return
	}
	// Whether or not the account exists (or has a password), the same work is done and the same answer given.
	user, err := s.Store.UserByEmail(r.Context(), in.Email)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internal(w, r, err)
		return
	}
	hash := s.dummyHash
	if err == nil && user.HasPassword() {
		hash = user.PasswordHash
	}
	// Passwords over the maximum cannot be valid; skip hashing them so they cannot be used to burn CPU.
	tooLong := len(in.Password) > auth.MaxPasswordLen*4
	ok := false
	if !tooLong {
		ok, _ = auth.Verify(in.Password, hash)
	}
	if !ok || err != nil || !user.HasPassword() {
		s.Store.Audit(r.Context(), user.ID, "", "login.failure", map[string]string{"email_tag": tag})
		if wait, blocked := s.Limits.loginFailed(keys); blocked {
			s.Store.Audit(r.Context(), "", "", "login.locked", map[string]string{"email_tag": tag, "seconds": fmt.Sprint(int(wait.Seconds()))})
		}
		fail(w, http.StatusUnauthorized, "invalid_credentials", "that email and password do not match")
		return
	}
	if auth.NeedsRehash(user.PasswordHash, s.PasswordParams) {
		if nh, err := auth.Hash(in.Password, s.PasswordParams); err == nil {
			if err := s.Store.SetPasswordHash(r.Context(), user.ID, nh); err != nil {
				s.Log.Error("rehash", "err", err)
			}
		}
	}
	s.Limits.Login.Reset(keys.pair)
	// A new token on every login: an old cookie is never promoted.
	tok, sess, err := s.Store.CreateSession(r.Context(), user.ID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.Store.Audit(r.Context(), user.ID, "", "login.success", map[string]string{"method": "password"})
	s.setSessionCookie(w, tok, sess)
	middleware.WriteJSON(w, http.StatusOK, toUserJSON(user))
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(middleware.SessionCookie); err == nil {
		if err := s.Store.DeleteSession(r.Context(), c.Value); err != nil {
			s.internal(w, r, err)
			return
		}
	}
	s.Store.Audit(r.Context(), middleware.UserFrom(r.Context()).ID, "", "logout", nil)
	clearSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	middleware.WriteJSON(w, http.StatusOK, toUserJSON(middleware.UserFrom(r.Context())))
}
