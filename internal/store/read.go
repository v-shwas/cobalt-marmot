package store

import (
	"context"
)

// InventoryItem is one stack in a player's inventory.
type InventoryItem struct {
	ItemID   string `json:"itemId"`
	Quantity int64  `json:"quantity"`
}

// WalletView is the read-only state returned by GET /v1/wallets/{playerId}.
// Unknown players are reported as an empty wallet (balance 0) rather than 404:
// wallets are implicit and created on first credit, and zero-state is the
// natural answer for "what does this player have?".
type WalletView struct {
	Balance        int64           `json:"balance"`
	Inventory      []InventoryItem `json:"inventory"`
	ClaimedRewards []string        `json:"claimedRewards"`
}

// Get returns the full authoritative state of a player's wallet.
func (s *Store) Get(ctx context.Context, playerID string) (WalletView, error) {
	view := WalletView{
		Inventory:      []InventoryItem{},
		ClaimedRewards: []string{},
	}

	if err := s.db.QueryRowContext(ctx,
		`SELECT balance FROM wallets WHERE player_id = ?`, playerID,
	).Scan(&view.Balance); err != nil {
		// sql.ErrNoRows leaves Balance at 0, which is what we want.
		if !isNoRows(err) {
			return WalletView{}, err
		}
	}

	rows, err := s.db.QueryContext(ctx,
		`SELECT item_id, quantity FROM inventory WHERE player_id = ? ORDER BY item_id`, playerID)
	if err != nil {
		return WalletView{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var it InventoryItem
		if err := rows.Scan(&it.ItemID, &it.Quantity); err != nil {
			return WalletView{}, err
		}
		view.Inventory = append(view.Inventory, it)
	}
	if err := rows.Err(); err != nil {
		return WalletView{}, err
	}

	rrows, err := s.db.QueryContext(ctx,
		`SELECT reward_id FROM reward_claims WHERE player_id = ? ORDER BY reward_id`, playerID)
	if err != nil {
		return WalletView{}, err
	}
	defer rrows.Close()
	for rrows.Next() {
		var rid string
		if err := rrows.Scan(&rid); err != nil {
			return WalletView{}, err
		}
		view.ClaimedRewards = append(view.ClaimedRewards, rid)
	}
	if err := rrows.Err(); err != nil {
		return WalletView{}, err
	}

	return view, nil
}

// CheckInvariants verifies the core accounting invariant for every wallet:
// the materialized balance equals the sum of that player's ledger entries, and
// no balance is negative. Used by tests (and could back an audit endpoint).
func (s *Store) CheckInvariants(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `
		SELECT w.player_id, w.balance, COALESCE(SUM(l.delta), 0)
		FROM wallets w
		LEFT JOIN ledger l ON l.player_id = w.player_id
		GROUP BY w.player_id, w.balance`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			player    string
			balance   int64
			ledgerSum int64
		)
		if err := rows.Scan(&player, &balance, &ledgerSum); err != nil {
			return err
		}
		if balance != ledgerSum {
			return &InvariantError{Player: player, Balance: balance, LedgerSum: ledgerSum}
		}
		if balance < 0 {
			return &InvariantError{Player: player, Balance: balance, LedgerSum: ledgerSum, Negative: true}
		}
	}
	return rows.Err()
}
