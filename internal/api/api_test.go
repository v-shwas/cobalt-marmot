package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/v-shwas/cobalt-marmot/internal/store"
)

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "api_test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	ts := httptest.NewServer(NewServer(NewHandler(s)))
	t.Cleanup(func() {
		ts.Close()
		s.Close()
	})
	return ts
}

// post issues a POST with an optional Idempotency-Key and returns status, body,
// and the Idempotent-Replayed header.
func post(t *testing.T, ts *httptest.Server, path, idemKey, body string) (int, []byte, bool) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, ts.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if idemKey != "" {
		req.Header.Set("Idempotency-Key", idemKey)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b, resp.Header.Get("Idempotent-Replayed") == "true"
}

func getBalance(t *testing.T, ts *httptest.Server, player string) store.WalletView {
	t.Helper()
	resp, err := http.Get(ts.URL + "/v1/wallets/" + player)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	var v store.WalletView
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		t.Fatalf("decode wallet: %v", err)
	}
	return v
}

// Replaying an identical request with NO header still dedupes (natural key) and
// returns an identical body with the replay header set.
func TestDuplicateCreditNaturalKey(t *testing.T) {
	ts := newTestServer(t)
	body := `{"amount": 100, "reason": "battle"}`

	s1, b1, r1 := post(t, ts, "/v1/wallets/p1/credit", "", body)
	s2, b2, r2 := post(t, ts, "/v1/wallets/p1/credit", "", body)

	if s1 != 201 || s2 != 201 {
		t.Errorf("statuses = %d, %d, want 201, 201", s1, s2)
	}
	if r1 {
		t.Errorf("first request should not be a replay")
	}
	if !r2 {
		t.Errorf("second request should be a replay")
	}
	if !bytes.Equal(b1, b2) {
		t.Errorf("bodies differ:\n %s\n %s", b1, b2)
	}
	if got := getBalance(t, ts, "p1").Balance; got != 100 {
		t.Errorf("balance = %d, want 100", got)
	}
}

// Same Idempotency-Key with a different body is a conflict.
func TestIdempotencyKeyConflict(t *testing.T) {
	ts := newTestServer(t)
	s1, _, _ := post(t, ts, "/v1/wallets/p1/credit", "key-x", `{"amount": 100, "reason": "a"}`)
	s2, _, _ := post(t, ts, "/v1/wallets/p1/credit", "key-x", `{"amount": 999, "reason": "a"}`)
	if s1 != 201 {
		t.Errorf("first status = %d, want 201", s1)
	}
	if s2 != http.StatusConflict {
		t.Errorf("second status = %d, want 409", s2)
	}
}

func TestPurchaseInsufficientFundsHTTP(t *testing.T) {
	ts := newTestServer(t)
	post(t, ts, "/v1/wallets/p1/credit", "", `{"amount": 30, "reason": "battle"}`)
	status, _, _ := post(t, ts, "/v1/wallets/p1/purchase", "", `{"itemId": "sword", "price": 50}`)
	if status != 422 {
		t.Errorf("status = %d, want 422", status)
	}
	if got := getBalance(t, ts, "p1").Balance; got != 30 {
		t.Errorf("balance = %d, want 30 (unchanged)", got)
	}
}

// Input safety: malformed / negative / overflowing / missing inputs must be
// rejected at the boundary, never crash, never mutate state.
func TestInputValidation(t *testing.T) {
	ts := newTestServer(t)
	cases := []struct {
		name string
		path string
		body string
		want int
	}{
		{"negative amount", "/v1/wallets/p1/credit", `{"amount": -5, "reason": "x"}`, 400},
		{"zero amount", "/v1/wallets/p1/credit", `{"amount": 0, "reason": "x"}`, 400},
		{"decimal amount", "/v1/wallets/p1/credit", `{"amount": 1.5, "reason": "x"}`, 400},
		{"missing amount", "/v1/wallets/p1/credit", `{"reason": "x"}`, 400},
		{"garbage json", "/v1/wallets/p1/credit", `{not json`, 400},
		{"overflow amount", "/v1/wallets/p1/credit", `{"amount": 99999999999999999999999, "reason": "x"}`, 400},
		{"missing itemId", "/v1/wallets/p1/purchase", `{"price": 10}`, 400},
		{"negative price", "/v1/wallets/p1/purchase", `{"itemId": "x", "price": -1}`, 400},
		{"missing playerId in claim", "/v1/rewards/r1/claim", `{}`, 400},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, _, _ := post(t, ts, tc.path, "", tc.body)
			if status != tc.want {
				t.Errorf("status = %d, want %d", status, tc.want)
			}
		})
	}
	// State must be untouched by all the rejected requests.
	if got := getBalance(t, ts, "p1").Balance; got != 0 {
		t.Errorf("balance = %d, want 0 after only-invalid requests", got)
	}
}

// Oversized bodies are rejected before parsing.
func TestOversizedBody(t *testing.T) {
	ts := newTestServer(t)
	big := strings.Repeat("a", 5000)
	status, _, _ := post(t, ts, "/v1/wallets/p1/credit",
		"", fmt.Sprintf(`{"amount": 1, "reason": "%s"}`, big))
	if status != http.StatusRequestEntityTooLarge {
		t.Errorf("status = %d, want 413", status)
	}
}

// Concurrent HTTP purchases racing a balance that affords only some: exactly the
// affordable number succeed.
func TestConcurrentPurchasesHTTP(t *testing.T) {
	ts := newTestServer(t)
	post(t, ts, "/v1/wallets/p1/credit", "", `{"amount": 100, "reason": "battle"}`)

	const racers = 40
	const price = 10 // 10 affordable
	var success int64
	var wg sync.WaitGroup
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			body := fmt.Sprintf(`{"itemId": "item-%d", "price": %d}`, i, price)
			status, _, _ := post(t, ts, "/v1/wallets/p1/purchase", fmt.Sprintf("race-%d", i), body)
			if status == 201 {
				atomic.AddInt64(&success, 1)
			}
		}(i)
	}
	wg.Wait()

	if success != 10 {
		t.Errorf("successful purchases = %d, want 10", success)
	}
	if got := getBalance(t, ts, "p1").Balance; got != 0 {
		t.Errorf("balance = %d, want 0", got)
	}
}

// An unknown player reads back as an empty wallet (not 404).
func TestGetUnknownPlayer(t *testing.T) {
	ts := newTestServer(t)
	resp, err := http.Get(ts.URL + "/v1/wallets/ghost")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Errorf("status = %d, want 200", resp.StatusCode)
	}
	v := getBalance(t, ts, "ghost")
	if v.Balance != 0 || len(v.Inventory) != 0 || len(v.ClaimedRewards) != 0 {
		t.Errorf("unknown player = %+v, want zero-state", v)
	}
}
