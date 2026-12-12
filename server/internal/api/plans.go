package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/newtovaux/planserver/internal/middleware"
	"github.com/newtovaux/planserver/internal/store"
)

const (
	maxNameRunes = 200
	maxNoteRunes = 500
)

func etag(v int) string { return `"` + strconv.Itoa(v) + `"` }

type planJSON struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Role      store.Role      `json:"role"`
	Owner     string          `json:"owner_name"`
	Version   int             `json:"version"`
	UpdatedAt string          `json:"updated_at"`
	UpdatedBy string          `json:"updated_by,omitempty"`
	CreatedAt string          `json:"created_at"`
	SizeBytes int             `json:"size_bytes"`
	Blob      json.RawMessage `json:"blob,omitempty"`
}

func toPlanJSON(p store.PlanSummary, blob json.RawMessage) planJSON {
	return planJSON{p.ID, p.Name, p.Role, p.OwnerName, p.Version, tsFmt(p.UpdatedAt), p.UpdatedBy, tsFmt(p.CreatedAt), p.SizeBytes, blob}
}

// storeErr maps store errors to responses. Both "no such plan" and "no access" are 404, so ids cannot be probed.
func (s *Server) storeErr(w http.ResponseWriter, r *http.Request, err error) {
	var ce *store.ConflictError
	switch {
	case errors.Is(err, store.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", "no such plan")
	case errors.Is(err, store.ErrForbidden):
		fail(w, http.StatusForbidden, "forbidden", "you do not have permission to do that")
	case errors.As(err, &ce):
		extra := map[string]any{"current_version": ce.Current}
		if ce.SavedBy != "" {
			extra["saved_by"] = ce.SavedBy
		}
		if !ce.SavedAt.IsZero() {
			extra["saved_at"] = tsFmt(ce.SavedAt)
		}
		w.Header().Set("ETag", etag(ce.Current))
		middleware.WriteErrorExtra(w, http.StatusConflict, "version_conflict",
			fmt.Sprintf("the plan is now at version %d; reload it and try again", ce.Current), extra)
	default:
		s.internal(w, r, err)
	}
}

// ifMatch reads the required If-Match header (a quoted version number). It answers 428 or 400 itself.
func ifMatch(w http.ResponseWriter, r *http.Request) (int, bool) {
	h := strings.TrimSpace(r.Header.Get("If-Match"))
	if h == "" {
		fail(w, http.StatusPreconditionRequired, "precondition_required", `send If-Match: "<version>" with the version you loaded`)
		return 0, false
	}
	v, err := strconv.Atoi(strings.Trim(h, `"`))
	if err != nil || v < 1 {
		fail(w, http.StatusBadRequest, "bad_if_match", `If-Match must be a quoted version number such as "3"`)
		return 0, false
	}
	return v, true
}

func (s *Server) checkBlob(w http.ResponseWriter, blob json.RawMessage) bool {
	if int64(len(blob)) > s.Cfg.MaxBlobBytes {
		fail(w, http.StatusRequestEntityTooLarge, "too_large", fmt.Sprintf("the plan is larger than the %d byte limit", s.Cfg.MaxBlobBytes))
		return false
	}
	if err := s.ValidateBlob(blob); err != nil {
		fail(w, http.StatusUnprocessableEntity, "invalid_plan", err.Error())
		return false
	}
	return true
}

func (s *Server) listPlans(w http.ResponseWriter, r *http.Request) {
	plans, err := s.Store.ListPlans(r.Context(), middleware.UserFrom(r.Context()).ID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	out := make([]planJSON, len(plans))
	for i, p := range plans {
		out[i] = toPlanJSON(p, nil)
	}
	middleware.WriteJSON(w, http.StatusOK, map[string]any{"plans": out})
}

func (s *Server) createPlan(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string          `json:"name"`
		Blob json.RawMessage `json:"blob"`
		Note string          `json:"note"`
	}
	if !decode(w, r, s.Cfg.MaxBlobBytes+planOverhead, &in) {
		return
	}
	name, ok := cleanText(in.Name, maxNameRunes, true)
	if !ok {
		fail(w, http.StatusUnprocessableEntity, "invalid_name", "the name must be 1 to 200 characters with no control characters")
		return
	}
	note, ok := cleanText(in.Note, maxNoteRunes, false)
	if !ok {
		fail(w, http.StatusUnprocessableEntity, "invalid_note", "the note must be at most 500 characters with no control characters")
		return
	}
	if !s.checkBlob(w, in.Blob) {
		return
	}
	p, err := s.Store.CreatePlan(r.Context(), middleware.UserFrom(r.Context()).ID, name, in.Blob, note)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	w.Header().Set("ETag", etag(p.Version))
	w.Header().Set("Location", "/api/plans/"+p.ID)
	middleware.WriteJSON(w, http.StatusCreated, toPlanJSON(p, nil))
}

func (s *Server) getPlan(w http.ResponseWriter, r *http.Request) {
	p, blob, err := s.Store.GetPlan(r.Context(), r.PathValue("id"), middleware.UserFrom(r.Context()).ID)
	if err != nil {
		s.storeErr(w, r, err)
		return
	}
	w.Header().Set("ETag", etag(p.Version))
	middleware.WriteJSON(w, http.StatusOK, toPlanJSON(p, blob))
}

func (s *Server) savePlan(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFrom(r.Context())
	id := r.PathValue("id")
	// Look the plan up before reading the body or the header: a stranger learns nothing, not even "428".
	if _, err := s.Store.PlanRole(r.Context(), id, user.ID); err != nil {
		s.storeErr(w, r, err)
		return
	}
	expected, ok := ifMatch(w, r)
	if !ok {
		return
	}
	var in struct {
		Blob json.RawMessage `json:"blob"`
		Note string          `json:"note"`
	}
	if !decode(w, r, s.Cfg.MaxBlobBytes+planOverhead, &in) {
		return
	}
	note, ok := cleanText(in.Note, maxNoteRunes, false)
	if !ok {
		fail(w, http.StatusUnprocessableEntity, "invalid_note", "the note must be at most 500 characters with no control characters")
		return
	}
	if !s.checkBlob(w, in.Blob) {
		return
	}
	p, err := s.Store.SaveVersion(r.Context(), id, user.ID, expected, in.Blob, note)
	if err != nil {
		s.storeErr(w, r, err)
		return
	}
	w.Header().Set("ETag", etag(p.Version))
	middleware.WriteJSON(w, http.StatusOK, toPlanJSON(p, nil))
}

type versionJSON struct {
	Version   int             `json:"version"`
	SizeBytes int             `json:"size_bytes"`
	Note      string          `json:"note,omitempty"`
	CreatedAt string          `json:"created_at"`
	CreatedBy string          `json:"created_by,omitempty"`
	Blob      json.RawMessage `json:"blob,omitempty"`
}

func toVersionJSON(v store.VersionInfo, blob json.RawMessage) versionJSON {
	return versionJSON{v.Version, v.SizeBytes, v.Note, tsFmt(v.CreatedAt), v.CreatedBy, blob}
}

func (s *Server) listVersions(w http.ResponseWriter, r *http.Request) {
	vs, err := s.Store.ListVersions(r.Context(), r.PathValue("id"), middleware.UserFrom(r.Context()).ID)
	if err != nil {
		s.storeErr(w, r, err)
		return
	}
	out := make([]versionJSON, len(vs))
	for i, v := range vs {
		out[i] = toVersionJSON(v, nil)
	}
	middleware.WriteJSON(w, http.StatusOK, map[string]any{"versions": out})
}

func (s *Server) getVersion(w http.ResponseWriter, r *http.Request) {
	v, err := strconv.Atoi(r.PathValue("v"))
	if err != nil || v < 1 {
		fail(w, http.StatusNotFound, "not_found", "no such version")
		return
	}
	info, blob, err := s.Store.GetVersion(r.Context(), r.PathValue("id"), middleware.UserFrom(r.Context()).ID, v)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			fail(w, http.StatusNotFound, "not_found", "no such plan or version")
			return
		}
		s.internal(w, r, err)
		return
	}
	middleware.WriteJSON(w, http.StatusOK, toVersionJSON(info, blob))
}

func (s *Server) renamePlan(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !decode(w, r, smallBody, &in) {
		return
	}
	user := middleware.UserFrom(r.Context())
	// Check access before judging the body, so a stranger learns nothing from a 422.
	if _, err := s.Store.PlanRole(r.Context(), r.PathValue("id"), user.ID); err != nil {
		s.storeErr(w, r, err)
		return
	}
	name, ok := cleanText(in.Name, maxNameRunes, true)
	if !ok {
		fail(w, http.StatusUnprocessableEntity, "invalid_name", "the name must be 1 to 200 characters with no control characters")
		return
	}
	p, err := s.Store.RenamePlan(r.Context(), r.PathValue("id"), user.ID, name)
	if err != nil {
		s.storeErr(w, r, err)
		return
	}
	middleware.WriteJSON(w, http.StatusOK, toPlanJSON(p, nil))
}
