package store

import (
	"database/sql"
	"errors"
	"fmt"
)

func isNoRows(err error) bool { return errors.Is(err, sql.ErrNoRows) }

// InvariantError reports a violation of the ledger/balance accounting invariant.
type InvariantError struct {
	Player    string
	Balance   int64
	LedgerSum int64
	Negative  bool
}

func (e *InvariantError) Error() string {
	if e.Negative {
		return fmt.Sprintf("invariant violated: player %q has negative balance %d", e.Player, e.Balance)
	}
	return fmt.Sprintf("invariant violated: player %q balance=%d but ledger sum=%d",
		e.Player, e.Balance, e.LedgerSum)
}
