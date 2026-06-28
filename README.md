# cobalt-marmot

A small, durable **wallet / economy service** that sits behind a game. It
implements the slice from *earning currency* → *spending it in a shop* →
*claiming a one-time reward*, and its single overriding goal is to **never lose
or duplicate a player's money or items** — even under duplicate requests and a
`kill -9` at any moment.

- Language: **Go** (standard library HTTP + Go 1.22 routing).
- Store: **embedded SQLite** in WAL mode (`synchronous=FULL`), pure-Go driver,
  no cgo.
- Correctness model in one line: **every mutation is one SQLite transaction that
  applies the effect and records its idempotent response together**, so a
  duplicate replays and a crash is all-or-nothing.

See **[DESIGN.md](DESIGN.md)** for the full reasoning (datastore choice,
idempotency, atomicity/durability, isolation) and **[RESILIENCE.md](RESILIENCE.md)**
for the cross-service exactly-once story.

## Run it

### Option A — Docker (recommended for graders)

```bash
docker compose up --build
# service on http://127.0.0.1:8080, state persisted in the 'economy-data' volume
```

Or with the Dockerfile directly:

```bash
docker build -t cobalt-marmot .
docker run -p 8080:8080 -v cobalt-data:/data cobalt-marmot
```

### Option B — locally with Go (1.22+)

```bash
go run ./cmd/server
# ADDR defaults to :8080, DB_PATH defaults to ./data/economy.db
```

Configuration (env vars): `ADDR` (listen address), `DB_PATH` (SQLite file path).

## Exercise it

With the service running, the included script walks the whole contract
(credit → replay → purchase → overspend rejection → claim → re-claim → final
state):

```bash
./scripts/demo.sh            # uses BASE=http://127.0.0.1:8080 by default
```

Or by hand:

```bash
# earn currency (simulated battle payout); send an Idempotency-Key to dedup retries
curl -X POST localhost:8080/v1/wallets/alice/credit \
  -H 'Idempotency-Key: payout-1' -H 'Content-Type: application/json' \
  -d '{"amount": 500, "reason": "battle_payout"}'

# spend it (atomic debit + grant); insufficient funds => 422, no partial effect
curl -X POST localhost:8080/v1/wallets/alice/purchase \
  -H 'Content-Type: application/json' \
  -d '{"itemId": "sword", "price": 200}'

# claim a one-time reward (claim-once per player)
curl -X POST localhost:8080/v1/rewards/welcome-bonus/claim \
  -H 'Content-Type: application/json' \
  -d '{"playerId": "alice"}'

# read authoritative state
curl localhost:8080/v1/wallets/alice
# {"balance":300,"inventory":[{"itemId":"sword","quantity":1}],"claimedRewards":["welcome-bonus"]}
```

## Test it

```bash
go test ./...                # unit + concurrency + duplicate + input-safety tests
```

Key tests:

- `TestConcurrentPurchasesRaceBalance` / `TestConcurrentPurchasesHTTP` — many
  purchases race a balance that affords only some; exactly the affordable number
  succeed, balance never goes negative.
- `TestConcurrentDuplicatesApplyOnce` — the same request fired concurrently with
  one key applies exactly one effect.
- `TestInputValidation` / `TestOversizedBody` — malformed, negative, decimal,
  overflowing, missing, and oversized inputs are rejected at the boundary.

### Crash / durability test

Builds the binary, credits 100 acked operations, **hard-kills** the process
(`kill -9` / `Stop-Process -Force`), restarts, asserts the committed balance
survived, then re-sends the same keys and asserts no double-credit:

```bash
./scripts/crash_test.sh        # Linux/macOS
pwsh ./scripts/crash_test.ps1  # Windows
```

## API contract

| Method & path | Body | Success |
|---|---|---|
| `POST /v1/wallets/{playerId}/credit` | `{"amount": int>0, "reason": str}` | `201`/`200` `{playerId, balance, credited}` |
| `POST /v1/wallets/{playerId}/purchase` | `{"itemId": str, "price": int>0}` | `201`/`200` `{playerId, balance, itemId}`; `422` insufficient funds |
| `POST /v1/rewards/{rewardId}/claim` | `{"playerId": str}` | `201`/`200` `{playerId, rewardId, claimed}` |
| `GET /v1/wallets/{playerId}` | — | `200` `{balance, inventory, claimedRewards}` |

- Send an `Idempotency-Key` header to dedup retries explicitly; without one, an
  identical replayed request is still deduplicated via a natural key.
- A replayed response carries `Idempotent-Replayed: true` but an otherwise
  byte-identical body.
- Errors: `{"error":{"code":"...","message":"..."}}`. Currency is integer coins.

Full details and limits in [DESIGN.md](DESIGN.md).
