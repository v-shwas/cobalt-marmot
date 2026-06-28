# RESILIENCE

## The problem

The item grant moves to a **separate inventory service**, reached over an API
that can **time out, fail, or process the same request twice**, and which
**cannot share a transaction** with our currency store. A purchase is now a
distributed operation: debit currency *here*, grant the item *there*. We can no
longer make both atomic with one `COMMIT`, so we must engineer exactly-once
end-to-end.

## The partial-failure window

After we debit and commit locally, but before the inventory service has
*confirmed* the grant, we are exposed. Concretely:

1. We debit + commit. We call inventory. The call times out. Did the grant
   happen? Unknown — the timeout tells us nothing.
2. We retry. If inventory already granted, a naive retry double-grants.
3. Or we crash after the debit commit but before we ever call inventory: a debit
   with no grant, lost forever if we don't remember to finish it.

The window is "**locally committed debit, not-yet-confirmed remote grant.**"

## Approach: transactional outbox + idempotent consumer + reconciliation

**1. Outbox (closes the crash window).** In the *same local transaction* as the
debit, insert a row into an `outbox` table:
`(purchase_id, player_id, item_id, status='PENDING')`. Because it commits
atomically with the debit, a crash can never leave a debit without a durable
"I still owe this grant" record. This is the same single-transaction trick the
monolith already relies on, applied to the intent to call the remote service.

**2. Relay with at-least-once delivery.** A background worker polls
`outbox WHERE status='PENDING'` and calls the inventory service, **retrying with
backoff** until it gets a definitive success. On success it marks the row
`CONFIRMED`. At-least-once delivery means duplicates are not just possible, they
are expected — which is fine because of step 3.

**3. Idempotent consumer (turns at-least-once into exactly-once).** Every call to
inventory carries a stable idempotency key — the `purchase_id`. The inventory
service deduplicates on it (the very mechanism this repo already implements for
its own endpoints). So a timed-out-then-retried grant, or a relay that fires
twice, results in **one** grant. The debit happened once locally; the grant
happens once remotely; the `purchase_id` ties them together.

This makes the purchase exactly-once end-to-end: the outbox guarantees the grant
is *eventually attempted* (no lost grant), and the consumer's idempotency
guarantees it is *applied at most once* (no double grant).

**Why not a synchronous saga with compensation?** Compensation (refund the
currency if the grant ultimately fails) is a valid fallback and I'd keep it for
the terminal case — e.g. the item no longer exists, so the grant can never
succeed and we refund via a compensating credit (itself idempotent, keyed by
`purchase_id`). But compensation makes the failure *visible* to the player
(money leaves, then returns) and needs careful handling of the "refund races a
late-succeeding grant" case. The outbox keeps the **happy path and transient
failures** invisible and exactly-once; compensation is reserved for
*permanent* grant failures. Reservation/escrow (hold funds `PENDING`, capture on
grant, release on failure) is the other option — stronger "no debit without
grant" optics, but more moving parts than the outbox needs here.

**4. Reconciliation (the safety net).** A periodic job audits invariants:
outbox rows stuck `PENDING` past a threshold get re-driven; for confirmed grants
it can cross-check our ledger against the inventory service's record. Anything
the happy path misses, reconciliation catches.

## Sub-question: currency was double-granted to some players last week

**Detect.** The append-only **ledger is the audit trail.** Two signals:

- *Invariant check:* for every wallet, `balance == SUM(ledger.delta)` must hold
  (`CheckInvariants` in this repo). A bug that bumped `balance` without a
  matching ledger row shows up immediately as drift.
- *Duplicate-effect query:* if the double-credit came from a replayed payout,
  group ledger rows by their idempotency/effect key (or by
  `(player, reason, amount, time-bucket)`) and flag keys that produced **more
  than one** credit entry. That set is exactly the players and amounts affected.

**Correct, without downtime.** For each duplicated credit, write a
**compensating ledger entry** (a negative `delta` that reverses the extra grant)
inside a transaction that also decrements the materialized balance — the same
atomic path every mutation already uses, so it's safe to run live. The
correction is itself **idempotent** (keyed by the offending entry's id), so the
fix can be re-run safely and can't over-correct. Players who already spent the
phantom currency are surfaced by the audit (their corrected balance would go
negative); those are handled by policy (e.g. allow a one-time negative and claw
back from future credits) rather than by silently breaking the non-negative
invariant.

**What would have caught it sooner.** Three things, in order of strength:

1. **A unique constraint on the effect key** (idempotency key per credit) at the
   write path — this repo's design makes a replayed payout a no-op, so the bug
   could not have produced a second credit in the first place.
2. **The continuous invariant check** (`balance == SUM(ledger)`) run as a
   monitored job — drift would have alerted within minutes, not a week.
3. **Per-payout source idempotency** end-to-end (the battle service sends a
   stable payout id), so even an upstream double-fire is deduplicated here.
