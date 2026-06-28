package store

// schemaSQL is the full database schema. It is applied with CREATE ... IF NOT
// EXISTS on every boot so startup is idempotent.
//
// Design notes (see DESIGN.md for the full reasoning):
//   - wallets holds the *materialized* balance. It is the authoritative,
//     fast-read number and is updated in the same transaction as the ledger.
//   - ledger is an append-only journal of every balance change. The invariant
//     `wallets.balance == SUM(ledger.delta)` must always hold and is asserted
//     in tests. The ledger is also our audit trail for detecting/correcting
//     bad grants after the fact.
//   - reward_claims enforces claim-once per (reward, player) via its PRIMARY
//     KEY, independently of the idempotency table.
//   - idempotency stores the first response for a given key so a duplicate
//     request returns the exact same status + body. Written in the SAME
//     transaction as the effect, so a crash can never leave an effect applied
//     without its idempotency record (or vice-versa).
const schemaSQL = `
CREATE TABLE IF NOT EXISTS wallets (
    player_id  TEXT    PRIMARY KEY,
    balance    INTEGER NOT NULL DEFAULT 0 CHECK (balance >= 0)
);

CREATE TABLE IF NOT EXISTS ledger (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    player_id  TEXT    NOT NULL,
    delta      INTEGER NOT NULL,            -- +credit, -debit
    reason     TEXT    NOT NULL,            -- 'credit' | 'purchase'
    ref        TEXT,                        -- itemId, free-text reason, etc.
    created_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE INDEX IF NOT EXISTS idx_ledger_player ON ledger(player_id);

CREATE TABLE IF NOT EXISTS inventory (
    player_id   TEXT    NOT NULL,
    item_id     TEXT    NOT NULL,
    quantity    INTEGER NOT NULL DEFAULT 1 CHECK (quantity > 0),
    acquired_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    PRIMARY KEY (player_id, item_id)
);

CREATE TABLE IF NOT EXISTS reward_claims (
    reward_id  TEXT NOT NULL,
    player_id  TEXT NOT NULL,
    claimed_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    PRIMARY KEY (reward_id, player_id)
);

CREATE TABLE IF NOT EXISTS idempotency (
    idem_key      TEXT    PRIMARY KEY,
    request_hash  TEXT    NOT NULL,
    status_code   INTEGER NOT NULL,
    response_body BLOB    NOT NULL,
    created_at    TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
`
