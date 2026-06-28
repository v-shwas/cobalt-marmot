package api

import (
	"encoding/json"
	"net/http"
)

// apiError is a boundary error that maps cleanly onto an HTTP response. All
// error responses share the shape {"error":{"code":...,"message":...}}.
type apiError struct {
	Status  int
	Code    string
	Message string
}

func (e *apiError) Error() string { return e.Code + ": " + e.Message }

func validationErr(msg string) *apiError {
	return &apiError{Status: http.StatusBadRequest, Code: "validation_error", Message: msg}
}

// writeJSON writes a status code and pre-marshaled body with the JSON content
// type. Bodies produced by the store are already valid JSON bytes.
func writeJSON(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func writeError(w http.ResponseWriter, e *apiError) {
	body, _ := json.Marshal(map[string]any{
		"error": map[string]string{"code": e.Code, "message": e.Message},
	})
	writeJSON(w, e.Status, body)
}
