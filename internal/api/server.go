package api

import (
	"encoding/json"
	"log"
	"net/http"
	"runtime/debug"
)

// NewServer wires the routes (using Go 1.22 method+pattern routing) and wraps
// them with panic recovery so a single bad request can never take the process
// down — durability of the running service is part of the contract.
func NewServer(h *Handler) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /v1/wallets/{playerId}/credit", h.credit)
	mux.HandleFunc("POST /v1/wallets/{playerId}/purchase", h.purchase)
	mux.HandleFunc("POST /v1/rewards/{rewardId}/claim", h.claim)
	mux.HandleFunc("GET /v1/wallets/{playerId}", h.getWallet)

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []byte(`{"status":"ok"}`))
	})

	return recoverMiddleware(mux)
}

// recoverMiddleware converts a panic in any handler into a 500 instead of
// crashing the server.
func recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("panic recovered: %v\n%s", rec, debug.Stack())
				writeError(w, &apiError{
					Status:  http.StatusInternalServerError,
					Code:    "internal_error",
					Message: "an unexpected error occurred",
				})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// mustMarshal marshals values we control (response views) to JSON bytes.
func mustMarshal(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
