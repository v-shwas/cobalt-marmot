#!/usr/bin/env bash
# Durability + exactly-once-across-crash test (Linux/macOS).
#
# Proves: (1) every credit acked before a `kill -9` survives a restart, and
# (2) re-sending the same idempotent requests after the crash does not
# double-apply them.
#
# Usage (from repo root):  ./scripts/crash_test.sh
set -euo pipefail

PORT=8085
BASE="http://127.0.0.1:${PORT}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BIN="${ROOT}/bin/server"
DBDIR="$(mktemp -d)"
export DB_PATH="${DBDIR}/economy.db"
export ADDR=":${PORT}"

cleanup() { [[ -n "${PID:-}" ]] && kill -9 "${PID}" 2>/dev/null || true; rm -rf "${DBDIR}"; }
trap cleanup EXIT

fail() { echo "FAIL: $1" >&2; exit 1; }

start_server() {
  "${BIN}" &
  PID=$!
  for _ in $(seq 1 50); do
    if curl -fsS "${BASE}/healthz" >/dev/null 2>&1; then return; fi
    sleep 0.1
  done
  fail "server did not become ready"
}

credit() { # player key amount
  curl -fsS -X POST "${BASE}/v1/wallets/$1/credit" \
    -H "Idempotency-Key: $2" -H "Content-Type: application/json" \
    -d "{\"amount\": $3, \"reason\": \"battle\"}" >/dev/null
}

balance() { curl -fsS "${BASE}/v1/wallets/$1" | sed -n 's/.*"balance":\([0-9]*\).*/\1/p'; }

echo "Building server..."
( cd "${ROOT}" && go build -o "${BIN}" ./cmd/server )

echo "[1] start, credit 100 acked operations"
start_server
for i in $(seq 1 100); do credit p1 "k$i" 1; done
[[ "$(balance p1)" == "100" ]] || fail "balance before crash != 100"

echo "[2] HARD KILL (kill -9)"
kill -9 "${PID}"; wait "${PID}" 2>/dev/null || true

echo "[3] restart, assert committed state survived"
start_server
[[ "$(balance p1)" == "100" ]] || fail "balance after restart != 100 (durability lost!)"
echo "    durability OK: balance still 100 after kill -9"

echo "[4] retry the SAME 100 keys + 100 new ones"
for i in $(seq 1 200); do credit p1 "k$i" 1; done
[[ "$(balance p1)" == "200" ]] || fail "final balance != 200 (exactly-once violated!)"
echo "    exactly-once OK: retried keys did not double-credit (balance=200)"

echo "PASS: durability + exactly-once across a hard crash"
