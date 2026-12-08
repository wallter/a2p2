package core

// A memo of composite signatures that verified (D85). A record or log
// entry often reaches a machine more than once: an offer built from a
// stale summary carries records the peer already holds, often its own,
// and the same record can come from two peers. Each copy was checked in
// full, about a millisecond of ML-DSA-87 and P-384 work each time.
//
// The memo remembers only successes, keyed by SHA-384 over the domain,
// the signer's whole public key, the message and the signature, so a hit
// means these exact bytes verified under this exact key before. Anything
// that differs in one bit is a miss and is checked in full; a failure is
// never remembered. It is bounded: two generations of verifyMemoSize keys,
// the older dropped when the newer fills.

import (
	"crypto/sha512"
	"encoding/binary"
	"sync"
	"sync/atomic"
)

// verifyMemoSize is the keys of one generation; two are kept (about
// 2 × 8,192 × 48 bytes of keys).
const verifyMemoSize = 8192

type memoKey [sha512.Size384]byte

var verifyMemo struct {
	mu        sync.Mutex
	cur, prev map[memoKey]struct{}
}

// Counts of composite verifications: checked in full, and answered by
// the memo. Read with VerifyCounts.
var verifyChecked, verifyRemembered atomic.Int64

// VerifyCounts returns how many composite signatures this process has
// checked in full and how many the memo answered. For tests and
// diagnostics.
func VerifyCounts() (checked, remembered int64) {
	return verifyChecked.Load(), verifyRemembered.Load()
}

func memoKeyOf(p *PublicKey, ctx string, msg, sig []byte) memoKey {
	h := sha512.New384()
	var n [8]byte
	for _, part := range [][]byte{[]byte(ctx), p.raw, msg, sig} {
		binary.BigEndian.PutUint64(n[:], uint64(len(part)))
		h.Write(n[:])
		h.Write(part)
	}
	var k memoKey
	h.Sum(k[:0])
	return k
}

func memoHas(k memoKey) bool {
	verifyMemo.mu.Lock()
	defer verifyMemo.mu.Unlock()
	_, ok := verifyMemo.cur[k]
	if !ok {
		_, ok = verifyMemo.prev[k]
	}
	return ok
}

func memoAdd(k memoKey) {
	verifyMemo.mu.Lock()
	defer verifyMemo.mu.Unlock()
	if verifyMemo.cur == nil || len(verifyMemo.cur) >= verifyMemoSize {
		verifyMemo.prev, verifyMemo.cur = verifyMemo.cur, map[memoKey]struct{}{}
	}
	verifyMemo.cur[k] = struct{}{}
}

// ForgetVerified empties the memo, so that the next check of anything is
// a full one: for benchmarks that price the full check.
func ForgetVerified() {
	verifyMemo.mu.Lock()
	defer verifyMemo.mu.Unlock()
	verifyMemo.cur, verifyMemo.prev = nil, nil
}
