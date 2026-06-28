package store

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func mustGet(t *testing.T, s *Store, player string) WalletView {
	t.Helper()
	v, err := s.Get(context.Background(), player)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	return v
}

// A duplicate credit (same idempotency key + same request) must apply once and
// return a byte-identical response.
func TestCreditIsIdempotent(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	r1, err := s.Credit(ctx, "p1", 100, "battle", "k-credit", "fp1")
	if err != nil {
		t.Fatalf("credit 1: %v", err)
	}
	r2, err := s.Credit(ctx, "p1", 100, "battle", "k-credit", "fp1")
	if err != nil {
		t.Fatalf("credit 2: %v", err)
	}

	if r1.Replayed {
		t.Errorf("first credit should not be a replay")
	}
	if !r2.Replayed {
		t.Errorf("second credit should be a replay")
	}
	if string(r1.Body) != string(r2.Body) {
		t.Errorf("replay body differs:\n %s\n %s", r1.Body, r2.Body)
	}
	if got := mustGet(t, s, "p1").Balance; got != 100 {
		t.Errorf("balance = %d, want 100 (credit applied once)", got)
	}
}

// Reusing a key with a different request body is a conflict.
func TestIdempotencyConflict(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	if _, err := s.Credit(ctx, "p1", 100, "battle", "k1", "fpA"); err != nil {
		t.Fatalf("credit: %v", err)
	}
	_, err := s.Credit(ctx, "p1", 200, "battle", "k1", "fpB")
	if err != ErrIdemConflict {
		t.Fatalf("err = %v, want ErrIdemConflict", err)
	}
}

// Insufficient funds rejects with 422 and applies nothing.
func TestPurchaseInsufficientFunds(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	if _, err := s.Credit(ctx, "p1", 30, "battle", "c1", "f1"); err != nil {
		t.Fatalf("credit: %v", err)
	}
	res, err := s.Purchase(ctx, "p1", "sword", 50, "buy1", "fp-buy")
	if err != nil {
		t.Fatalf("purchase: %v", err)
	}
	if res.Status != 422 {
		t.Errorf("status = %d, want 422", res.Status)
	}
	v := mustGet(t, s, "p1")
	if v.Balance != 30 {
		t.Errorf("balance = %d, want 30 (unchanged)", v.Balance)
	}
	if len(v.Inventory) != 0 {
		t.Errorf("inventory = %v, want empty (no partial grant)", v.Inventory)
	}
}

// A successful purchase debits and grants atomically.
func TestPurchaseSuccess(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	mustCredit(t, s, "p1", 100)
	res, err := s.Purchase(ctx, "p1", "sword", 60, "buy1", "fp-buy")
	if err != nil {
		t.Fatalf("purchase: %v", err)
	}
	if res.Status != 201 {
		t.Errorf("status = %d, want 201", res.Status)
	}
	v := mustGet(t, s, "p1")
	if v.Balance != 40 {
		t.Errorf("balance = %d, want 40", v.Balance)
	}
	if len(v.Inventory) != 1 || v.Inventory[0].ItemID != "sword" {
		t.Errorf("inventory = %v, want [sword]", v.Inventory)
	}
}

// Claim grants once per player; a second claim is a no-op grant (200) and the
// reward appears once.
func TestClaimOncePerPlayer(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	r1, err := s.Claim(ctx, "daily", "p1", "claim-k1", "fp-c1")
	if err != nil {
		t.Fatalf("claim 1: %v", err)
	}
	if r1.Status != 201 {
		t.Errorf("first claim status = %d, want 201", r1.Status)
	}
	// Same player, a DIFFERENT idempotency key: still must not double-grant.
	r2, err := s.Claim(ctx, "daily", "p1", "claim-k2", "fp-c2")
	if err != nil {
		t.Fatalf("claim 2: %v", err)
	}
	if r2.Status != 200 {
		t.Errorf("second claim status = %d, want 200 (already claimed)", r2.Status)
	}
	v := mustGet(t, s, "p1")
	if len(v.ClaimedRewards) != 1 || v.ClaimedRewards[0] != "daily" {
		t.Errorf("claimedRewards = %v, want [daily]", v.ClaimedRewards)
	}
}

// The headline concurrency test: many purchases race a balance that affords
// only some of them. Exactly the affordable number succeed; the balance never
// goes negative; the ledger invariant holds.
func TestConcurrentPurchasesRaceBalance(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	mustCredit(t, s, "p1", 100)

	const racers = 50
	const price = 10 // exactly 10 of 50 are affordable
	var success int64
	var wg sync.WaitGroup
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			// Distinct keys => these are distinct operations racing, not dupes.
			key := fmt.Sprintf("race-%d", i)
			res, err := s.Purchase(ctx, "p1", fmt.Sprintf("item-%d", i), price, key, key)
			if err != nil {
				t.Errorf("purchase: %v", err)
				return
			}
			if res.Status == 201 {
				atomic.AddInt64(&success, 1)
			}
		}(i)
	}
	wg.Wait()

	if success != 10 {
		t.Errorf("successful purchases = %d, want 10", success)
	}
	v := mustGet(t, s, "p1")
	if v.Balance != 0 {
		t.Errorf("balance = %d, want 0", v.Balance)
	}
	if v.Balance < 0 {
		t.Fatalf("balance went negative: %d", v.Balance)
	}
	if err := s.CheckInvariants(ctx); err != nil {
		t.Errorf("invariant: %v", err)
	}
}

// The same request fired concurrently with the SAME idempotency key must apply
// exactly one effect; all the rest are replays.
func TestConcurrentDuplicatesApplyOnce(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	const n = 40
	var applied int64
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := s.Credit(ctx, "p1", 25, "battle", "same-key", "same-fp")
			if err != nil {
				t.Errorf("credit: %v", err)
				return
			}
			if !res.Replayed {
				atomic.AddInt64(&applied, 1)
			}
		}()
	}
	wg.Wait()

	if applied != 1 {
		t.Errorf("applied effects = %d, want 1", applied)
	}
	if got := mustGet(t, s, "p1").Balance; got != 25 {
		t.Errorf("balance = %d, want 25 (credited once)", got)
	}
	if err := s.CheckInvariants(ctx); err != nil {
		t.Errorf("invariant: %v", err)
	}
}

func mustCredit(t *testing.T, s *Store, player string, amount int64) {
	t.Helper()
	if _, err := s.Credit(context.Background(), player, amount, "seed",
		fmt.Sprintf("seed-%s-%d", player, amount), fmt.Sprintf("seedfp-%s-%d", player, amount)); err != nil {
		t.Fatalf("seed credit: %v", err)
	}
}
