// Package middleware holds the HTTP plumbing shared by every route.
package middleware

import (
	"encoding/json"
	"net/http"
)

// WriteJSON writes v as the JSON response body.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false) // keep "<" and "&" readable in messages and plan blobs
	enc.Encode(v)
}

// ErrorBody is the shape of every error: {"error": {"code": "...", "message": "..."}}.
// Extra holds optional machine-readable fields (a version conflict names the current version).
type ErrorBody struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Extra   map[string]any `json:"-"`
}

func (e ErrorBody) MarshalJSON() ([]byte, error) {
	m := map[string]any{}
	for k, v := range e.Extra {
		m[k] = v
	}
	m["code"], m["message"] = e.Code, e.Message
	return json.Marshal(m)
}

// WriteError writes the standard error body.
func WriteError(w http.ResponseWriter, status int, code, message string) {
	WriteJSON(w, status, map[string]ErrorBody{"error": {Code: code, Message: message}})
}

// WriteErrorExtra is WriteError with extra fields inside the error object.
func WriteErrorExtra(w http.ResponseWriter, status int, code, message string, extra map[string]any) {
	WriteJSON(w, status, map[string]ErrorBody{"error": {Code: code, Message: message, Extra: extra}})
}
