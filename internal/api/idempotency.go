package api

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
)

// Idempotency keying (hybrid strategy — see DESIGN.md):
//
//   - If the caller supplies an Idempotency-Key header, that value is the key.
//     This is the explicit, Stripe-style contract a well-behaved client uses.
//   - Otherwise we derive a *natural* key from the request's semantic fields,
//     so that a client (or a test harness) that simply replays the identical
//     request is still deduplicated without any header.
//
// In BOTH cases we compute a request fingerprint from the semantic fields. The
// fingerprint is stored alongside the key; reusing a key with a different
// fingerprint is a client error (409), and the fingerprint is also the natural
// key's value. Hashing semantic fields (not raw bytes) means whitespace or key
// ordering differences don't defeat dedup.
const fieldSep = "\x1f" // ASCII unit separator: safe inside our identifiers

// fingerprint hashes the operation's semantic fields into a stable hex digest.
func fingerprint(parts ...string) string {
	h := sha256.New()
	for i, p := range parts {
		if i > 0 {
			h.Write([]byte(fieldSep))
		}
		h.Write([]byte(p))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// idemKey returns the effective idempotency key: the caller's header if present,
// otherwise an auto-derived key based on the request fingerprint. The prefixes
// keep the two namespaces from ever colliding.
func idemKey(r *http.Request, fp string) string {
	if k := strings.TrimSpace(r.Header.Get("Idempotency-Key")); k != "" {
		return "hdr:" + k
	}
	return "auto:" + fp
}
