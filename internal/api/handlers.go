package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/v-shwas/cobalt-marmot/internal/store"
)

// Handler holds the dependencies for the HTTP API.
type Handler struct {
	store *store.Store
}

// NewHandler builds the API handler around a store.
func NewHandler(s *store.Store) *Handler { return &Handler{store: s} }

// writeResult renders a store.Result (or a store-level error) as HTTP. A replay
// carries the Idempotent-Replayed header but an otherwise byte-identical body.
func (h *Handler) writeResult(w http.ResponseWriter, res store.Result, err error) {
	switch {
	case err == nil:
		if res.Replayed {
			w.Header().Set("Idempotent-Replayed", "true")
		}
		writeJSON(w, res.Status, res.Body)
	case errors.Is(err, store.ErrIdemConflict):
		writeError(w, &apiError{
			Status:  http.StatusConflict,
			Code:    "idempotency_key_conflict",
			Message: "this idempotency key was already used with a different request",
		})
	default:
		writeError(w, &apiError{
			Status:  http.StatusInternalServerError,
			Code:    "internal_error",
			Message: "an unexpected error occurred",
		})
	}
}

func (h *Handler) credit(w http.ResponseWriter, r *http.Request) {
	playerID := r.PathValue("playerId")
	if e := validateID(playerID, "playerId"); e != nil {
		writeError(w, e)
		return
	}
	var req creditReq
	if e := readJSON(w, r, &req); e != nil {
		writeError(w, e)
		return
	}
	amount, e := parsePositiveInt(req.Amount, "amount")
	if e != nil {
		writeError(w, e)
		return
	}
	if e := validateReason(req.Reason); e != nil {
		writeError(w, e)
		return
	}

	fp := fingerprint("credit", playerID, strconv.FormatInt(amount, 10), req.Reason)
	res, err := h.store.Credit(r.Context(), playerID, amount, req.Reason, idemKey(r, fp), fp)
	h.writeResult(w, res, err)
}

func (h *Handler) purchase(w http.ResponseWriter, r *http.Request) {
	playerID := r.PathValue("playerId")
	if e := validateID(playerID, "playerId"); e != nil {
		writeError(w, e)
		return
	}
	var req purchaseReq
	if e := readJSON(w, r, &req); e != nil {
		writeError(w, e)
		return
	}
	if e := validateID(req.ItemID, "itemId"); e != nil {
		writeError(w, e)
		return
	}
	price, e := parsePositiveInt(req.Price, "price")
	if e != nil {
		writeError(w, e)
		return
	}

	fp := fingerprint("purchase", playerID, req.ItemID, strconv.FormatInt(price, 10))
	res, err := h.store.Purchase(r.Context(), playerID, req.ItemID, price, idemKey(r, fp), fp)
	h.writeResult(w, res, err)
}

func (h *Handler) claim(w http.ResponseWriter, r *http.Request) {
	rewardID := r.PathValue("rewardId")
	if e := validateID(rewardID, "rewardId"); e != nil {
		writeError(w, e)
		return
	}
	var req claimReq
	if e := readJSON(w, r, &req); e != nil {
		writeError(w, e)
		return
	}
	if e := validateID(req.PlayerID, "playerId"); e != nil {
		writeError(w, e)
		return
	}

	fp := fingerprint("claim", rewardID, req.PlayerID)
	res, err := h.store.Claim(r.Context(), rewardID, req.PlayerID, idemKey(r, fp), fp)
	h.writeResult(w, res, err)
}

func (h *Handler) getWallet(w http.ResponseWriter, r *http.Request) {
	playerID := r.PathValue("playerId")
	if e := validateID(playerID, "playerId"); e != nil {
		writeError(w, e)
		return
	}
	view, err := h.store.Get(r.Context(), playerID)
	if err != nil {
		writeError(w, &apiError{
			Status:  http.StatusInternalServerError,
			Code:    "internal_error",
			Message: "an unexpected error occurred",
		})
		return
	}
	writeJSON(w, http.StatusOK, mustMarshal(view))
}
