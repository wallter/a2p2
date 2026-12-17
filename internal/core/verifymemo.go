package core

// SECURITY: memoize only successful record/entry verifications keyed by SHA-384(domain, pubkey, msg, sig) so any 1-bit change misses; failures never cached.
import (
	"crypto/sha512"
	"encoding/binary"
	"sync"
	"sync/atomic"
)

const verifyMemoSize = 8192

type memoKey [sha512.Size384]byte

var verifyMemo struct {
	mu        sync.Mutex
	cur, prev map[memoKey]struct{}
}

var verifyChecked, verifyRemembered atomic.Int64

func VerifyCounts() (checked, remembered int64) {
	return verifyChecked.Load(), verifyRemembered.Load()
}

func memoDomain(ctx string) bool { return ctx == recordDomain || ctx == entryDomain }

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

	if _, ok := verifyMemo.cur[k]; ok {
		return
	}
	if _, ok := verifyMemo.prev[k]; ok {
		return
	}
	if verifyMemo.cur == nil || len(verifyMemo.cur) >= verifyMemoSize {
		verifyMemo.prev, verifyMemo.cur = verifyMemo.cur, map[memoKey]struct{}{}
	}
	verifyMemo.cur[k] = struct{}{}
}
