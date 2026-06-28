package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

// maxBodyBytes caps request bodies. Anything larger is rejected with 413 before
// we attempt to parse it, so an oversized payload can never exhaust memory.
const maxBodyBytes = 4 << 10 // 4 KiB

const maxIDLen = 128
const maxReasonLen = 256

// Request bodies. amount/price use json.Number so we can reject non-integers,
// out-of-range values, and missing fields explicitly rather than silently
// coercing them.
type creditReq struct {
	Amount json.Number `json:"amount"`
	Reason string      `json:"reason"`
}

type purchaseReq struct {
	ItemID string      `json:"itemId"`
	Price  json.Number `json:"price"`
}

type claimReq struct {
	PlayerID string `json:"playerId"`
}

// readJSON enforces the body-size limit, decodes exactly one JSON object, and
// classifies failures. It never panics on malformed input.
func readJSON(w http.ResponseWriter, r *http.Request, dst any) *apiError {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return &apiError{Status: http.StatusRequestEntityTooLarge, Code: "payload_too_large", Message: "request body too large"}
		}
		return &apiError{Status: http.StatusBadRequest, Code: "invalid_json", Message: "request body is not valid JSON"}
	}
	if dec.More() {
		return &apiError{Status: http.StatusBadRequest, Code: "invalid_json", Message: "request body must contain a single JSON object"}
	}
	return nil
}

// parsePositiveInt validates that a JSON number is a present, integral, in-range
// value strictly greater than zero. This is the guard against amount:-5, a huge
// number that overflows int64, and a decimal where an integer is required.
func parsePositiveInt(n json.Number, field string) (int64, *apiError) {
	s := strings.TrimSpace(n.String())
	if s == "" {
		return 0, validationErr(field + " is required")
	}
	if strings.ContainsAny(s, ".eE") {
		return 0, validationErr(field + " must be an integer")
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, validationErr(field + " must be an integer within the supported range")
	}
	if v <= 0 {
		return 0, validationErr(field + " must be greater than zero")
	}
	return v, nil
}

// validateID checks a path/body identifier is present and bounded in length.
func validateID(s, field string) *apiError {
	if s == "" {
		return validationErr(field + " is required")
	}
	if len(s) > maxIDLen {
		return validationErr(field + " is too long")
	}
	return nil
}

// validateReason bounds the free-text reason. An empty reason is allowed.
func validateReason(s string) *apiError {
	if len(s) > maxReasonLen {
		return validationErr("reason is too long")
	}
	return nil
}
