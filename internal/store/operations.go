package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
)

// --- Wire response shapes -------------------------------------------------
//
// The store builds the response bodies itself because the exact bytes are what
// we persist for idempotent replay. Keeping the shapes next to the effect makes
// the "a duplicate returns the same response" guarantee easy to see. The
// success/replay distinction is carried in the HTTP status and the
// Idempotent-Replayed header, never in the body — so the body stays identical.

type creditResponse struct {
	PlayerID string `json:"playerId"`
	Balance  int64  `json:"balance"`
	Credited int64  `json:"credited"`
}

type purchaseResponse struct {
	PlayerID string `json:"playerId"`
	Balance  int64  `json:"balance"`
	ItemID   string `json:"itemId"`
}

type claimResponse struct {
	PlayerID string `json:"playerId"`
	RewardID string `json:"rewardId"`
	Claimed  bool   `json:"claimed"`
}

type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Balance *int64 `json:"balance,omitempty"`
	Price   *int64 `json:"price,omitempty"`
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		// Our response structs are fixed and always marshalable; a failure here
		// is a programming error, not a runtime condition.
		panic(err)
	}
	return b
}

// Credit adds currency to a wallet (simulating a battle payout). It creates the
// wallet on first use. Status 201 on first application, 200 on replay.
func (s *Store) Credit(ctx context.Context, playerID string, amount int64, reason, idemKey, reqHash string) (Result, error) {
	return s.apply(ctx, idemKey, reqHash, func(tx *sql.Tx) (int, []byte, error) {
		bal, err := readBalance(ctx, tx, playerID)
		if err != nil {
			return 0, nil, err
		}
		// Reject credits that would overflow int64 rather than wrapping money.
		if amount > math.MaxInt64-bal {
			return 422, mustJSON(errorBody{errorDetail{
				Code:    "balance_overflow",
				Message: "credit would overflow the maximum balance",
			}}), nil
		}
		newBal := bal + amount

		if _, err := tx.ExecContext(ctx,
			`INSERT INTO wallets (player_id, balance) VALUES (?, ?)
			 ON CONFLICT(player_id) DO UPDATE SET balance = balance + excluded.balance`,
			playerID, amount,
		); err != nil {
			return 0, nil, err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO ledger (player_id, delta, reason, ref) VALUES (?, ?, 'credit', ?)`,
			playerID, amount, reason,
		); err != nil {
			return 0, nil, err
		}
		return 201, mustJSON(creditResponse{PlayerID: playerID, Balance: newBal, Credited: amount}), nil
	})
}

// Purchase atomically debits price and grants itemId. Insufficient funds yields
// 422 with no partial effect. The debit uses a single conditional UPDATE so a
// balance can never go negative and concurrent racers can't both succeed.
func (s *Store) Purchase(ctx context.Context, playerID, itemID string, price int64, idemKey, reqHash string) (Result, error) {
	return s.apply(ctx, idemKey, reqHash, func(tx *sql.Tx) (int, []byte, error) {
		// The WHERE balance >= price guard is the whole concurrency story:
		// exactly one of two racing purchases that can only afford one will
		// match a row; the other affects zero rows and is rejected.
		res, err := tx.ExecContext(ctx,
			`UPDATE wallets SET balance = balance - ? WHERE player_id = ? AND balance >= ?`,
			price, playerID, price,
		)
		if err != nil {
			return 0, nil, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, nil, err
		}
		if n == 0 {
			bal, err := readBalance(ctx, tx, playerID)
			if err != nil {
				return 0, nil, err
			}
			b, p := bal, price
			return 422, mustJSON(errorBody{errorDetail{
				Code:    "insufficient_funds",
				Message: "wallet balance is too low for this purchase",
				Balance: &b,
				Price:   &p,
			}}), nil
		}

		if _, err := tx.ExecContext(ctx,
			`INSERT INTO ledger (player_id, delta, reason, ref) VALUES (?, ?, 'purchase', ?)`,
			playerID, -price, itemID,
		); err != nil {
			return 0, nil, err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO inventory (player_id, item_id, quantity) VALUES (?, ?, 1)
			 ON CONFLICT(player_id, item_id) DO UPDATE SET quantity = quantity + 1`,
			playerID, itemID,
		); err != nil {
			return 0, nil, err
		}

		bal, err := readBalance(ctx, tx, playerID)
		if err != nil {
			return 0, nil, err
		}
		return 201, mustJSON(purchaseResponse{PlayerID: playerID, Balance: bal, ItemID: itemID}), nil
	})
}

// Claim grants a reward at most once per player. The reward_claims PRIMARY KEY
// enforces claim-once independently of the idempotency layer, so even a fresh
// idempotency key cannot double-grant. Status 201 on the first claim, 200 if the
// player had already claimed it.
func (s *Store) Claim(ctx context.Context, rewardID, playerID, idemKey, reqHash string) (Result, error) {
	return s.apply(ctx, idemKey, reqHash, func(tx *sql.Tx) (int, []byte, error) {
		res, err := tx.ExecContext(ctx,
			`INSERT INTO reward_claims (reward_id, player_id) VALUES (?, ?)
			 ON CONFLICT(reward_id, player_id) DO NOTHING`,
			rewardID, playerID,
		)
		if err != nil {
			return 0, nil, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, nil, err
		}
		status := 201 // first claim
		if n == 0 {
			status = 200 // already claimed by this player
		}
		return status, mustJSON(claimResponse{PlayerID: playerID, RewardID: rewardID, Claimed: true}), nil
	})
}
