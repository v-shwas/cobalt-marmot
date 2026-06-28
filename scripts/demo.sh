#!/usr/bin/env bash
# Exercises the full contract against a running service.
# Start the service first (see README), then:  ./scripts/demo.sh
set -euo pipefail
BASE="${BASE:-http://127.0.0.1:8080}"
P="demo-player"

say() { echo; echo "### $1"; }

say "credit 500 (idempotency key 'seed')"
curl -fsS -X POST "${BASE}/v1/wallets/${P}/credit" \
  -H "Idempotency-Key: seed" -H "Content-Type: application/json" \
  -d '{"amount": 500, "reason": "battle_payout"}'; echo

say "replay the SAME credit -> same response, no double-credit"
curl -fsS -X POST "${BASE}/v1/wallets/${P}/credit" \
  -H "Idempotency-Key: seed" -H "Content-Type: application/json" \
  -d '{"amount": 500, "reason": "battle_payout"}' -i | grep -Ei "HTTP|Idempotent-Replayed|balance"; echo

say "purchase a sword for 200 (atomic debit + grant)"
curl -fsS -X POST "${BASE}/v1/wallets/${P}/purchase" \
  -H "Content-Type: application/json" \
  -d '{"itemId": "sword", "price": 200}'; echo

say "overspend: try to buy a castle for 1000000 -> 422, no partial effect"
curl -s -o /dev/null -w "HTTP %{http_code}\n" -X POST "${BASE}/v1/wallets/${P}/purchase" \
  -H "Content-Type: application/json" \
  -d '{"itemId": "castle", "price": 1000000}'

say "claim a one-time reward"
curl -fsS -X POST "${BASE}/v1/rewards/welcome-bonus/claim" \
  -H "Content-Type: application/json" \
  -d "{\"playerId\": \"${P}\"}"; echo

say "claim it again -> idempotent, still claimed once"
curl -s -o /dev/null -w "HTTP %{http_code}\n" -X POST "${BASE}/v1/rewards/welcome-bonus/claim" \
  -H "Content-Type: application/json" \
  -d "{\"playerId\": \"${P}\"}"

say "final state"
curl -fsS "${BASE}/v1/wallets/${P}"; echo
