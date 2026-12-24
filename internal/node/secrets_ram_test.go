package node

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

var (
	secretT0 = time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	secretK  = secretKey{Room: "r_room", Msg: "m1", ID: "s1"}
)

func sumHeld(s *secretRAM) int {
	n := 0
	for _, e := range s.entries {
		n += len(e.data)
	}
	return n
}

func TestASecretIsNotServedOrTakenAfterItsExpiryEvenIfNothingSweeps(t *testing.T) {
	t.Parallel()
	s := newSecretRAM()
	if err := s.Hold(secretK, "A", []string{"B"}, []byte("pw"), time.Minute, secretT0); err != nil {
		t.Fatal(err)
	}
	if b, _, ok := s.Serve(secretK, "B", secretT0.Add(time.Minute-1)); !ok || string(b) != "pw" {
		t.Fatalf("before expiry: %q %v", b, ok)
	}
	if _, _, ok := s.Serve(secretK, "B", secretT0.Add(time.Minute)); ok {
		t.Fatal("served at expiry")
	}
	if _, ok := s.Take(secretK, secretT0.Add(time.Minute)); ok {
		t.Fatal("taken at expiry")
	}
	if s.used != 0 || len(s.entries) != 0 {
		t.Fatalf("expired entry kept: used %d", s.used)
	}
	r := secretKey{Room: "r", Msg: "m", ID: "x"}
	if err := s.Admit(r, "A", []byte("pw"), time.Minute, secretT0); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Take(r, secretT0.Add(time.Minute)); ok {
		t.Fatal("recipient took an expired secret")
	}
}

func TestOnlyAListedMachineIsServedAndOnlyByTheAuthor(t *testing.T) {
	t.Parallel()
	s := newSecretRAM()
	_ = s.Hold(secretK, "A", []string{"B"}, []byte("pw"), time.Minute, secretT0)
	if _, _, ok := s.Serve(secretK, "C", secretT0); ok {
		t.Fatal("served an unlisted machine")
	}
	if _, _, ok := s.Serve(secretKey{"r_room", "m1", "other"}, "B", secretT0); ok {
		t.Fatal("served an unknown id")
	}
	r := newSecretRAM()
	_ = r.Admit(secretK, "A", []byte("pw"), time.Minute, secretT0)
	if _, _, ok := r.Serve(secretK, "B", secretT0); ok {
		t.Fatal("a recipient served a secret")
	}
	if _, _, ok := s.Serve(secretK, "B", secretT0); !ok {
		t.Fatal("not served")
	}
	ev := s.List(secretT0)[0].Events
	if len(ev) != 1 || ev[0].Kind != secretGetServed || ev[0].Machine != "B" {
		t.Fatalf("events %+v", ev)
	}
}

func TestInvalidatingAMessageRefusesEveryUseAtOnceAndZeroesTheBytes(t *testing.T) {
	t.Parallel()
	for _, role := range []string{"author", "recipient"} {
		s := newSecretRAM()
		if role == "author" {
			_ = s.Hold(secretK, "A", []string{"B"}, []byte("pw"), time.Hour, secretT0)
		} else {
			_ = s.Admit(secretK, "A", []byte("pw"), time.Hour, secretT0)
		}
		stored := s.entries[secretK].data
		s.Invalidate(secretK.Room, secretK.Msg, secretT0)
		if !bytes.Equal(stored, make([]byte, 2)) {
			t.Fatalf("%s: bytes not zeroed: %q", role, stored)
		}
		if _, _, ok := s.Serve(secretK, "B", secretT0); ok {
			t.Fatalf("%s: served", role)
		}
		if _, ok := s.Take(secretK, secretT0); ok {
			t.Fatalf("%s: taken", role)
		}
		if err := s.Admit(secretK, "A", []byte("pw"), time.Hour, secretT0); !errors.Is(err, errSecretRevoked) {
			t.Fatalf("%s: admit after invalidate: %v", role, err)
		}
		other := secretKey{secretK.Room, secretK.Msg, "s2"}
		if err := s.Admit(other, "A", []byte("pw"), time.Hour, secretT0); !errors.Is(err, errSecretRevoked) {
			t.Fatalf("%s: another id of the message: %v", role, err)
		}
		if s.used != 0 {
			t.Fatalf("%s: used %d", role, s.used)
		}
	}
}

func TestAnInvalidatedSecretNeverReturnsButItsTombstoneEndsWithTheMaximumLifetime(t *testing.T) {
	t.Parallel()
	s := newSecretRAM()
	s.Invalidate("r", "m", secretT0)
	k := secretKey{"r", "m", "s"}
	if err := s.Admit(k, "A", []byte("x"), time.Hour, secretT0.Add(secretMaxTTL-1)); !errors.Is(err, errSecretRevoked) {
		t.Fatalf("%v", err)
	}
	if err := s.Admit(k, "A", []byte("x"), time.Hour, secretT0.Add(secretMaxTTL)); err != nil {
		t.Fatalf("tombstone outlived the longest secret: %v", err)
	}
}

func TestRepeatingAnAdmitNeverExtendsTheExpiryOrCountsTwice(t *testing.T) {
	t.Parallel()
	s := newSecretRAM()
	if err := s.Admit(secretK, "A", []byte("pw"), time.Minute, secretT0); err != nil {
		t.Fatal(err)
	}
	want := s.entries[secretK].expires
	if err := s.Admit(secretK, "A", []byte("pw"), time.Hour, secretT0.Add(30*time.Second)); err != nil {
		t.Fatal(err)
	}
	if !s.entries[secretK].expires.Equal(want) || s.used != 2 {
		t.Fatalf("expires %v used %d", s.entries[secretK].expires, s.used)
	}
	if err := s.Admit(secretK, "B", []byte("pw"), time.Hour, secretT0); !errors.Is(err, errSecretConflict) {
		t.Fatalf("another author: %v", err)
	}
}

func TestAnAdmittedLifetimeIsCappedAndAnExpiredOneRefused(t *testing.T) {
	t.Parallel()
	s := newSecretRAM()
	if err := s.Admit(secretK, "A", []byte("pw"), 1000*time.Hour, secretT0); err != nil {
		t.Fatal(err)
	}
	if got := s.entries[secretK].expires; !got.Equal(secretT0.Add(secretMaxTTL)) {
		t.Fatalf("expires %v", got)
	}
	if err := s.Admit(secretKey{"r", "m", "z"}, "A", []byte("pw"), 0, secretT0); !errors.Is(err, errSecretExpired) {
		t.Fatalf("%v", err)
	}
	if err := s.Hold(secretKey{"r", "m", "y"}, "A", nil, []byte("pw"), 0, secretT0); err != nil {
		t.Fatal(err)
	}
	if got := s.entries[secretKey{"r", "m", "y"}].expires; !got.Equal(secretT0.Add(secretDefaultTTL)) {
		t.Fatalf("default ttl: %v", got)
	}
}

func TestTheBudgetRefusesWithoutEvictingALiveSecretAndFreesOnExpiry(t *testing.T) {
	t.Parallel()
	s := newSecretRAM()
	big := make([]byte, wire.SecretMaxBytes)
	n := secretRAMBudget / wire.SecretMaxBytes
	for i := 0; i < n; i++ {
		k := secretKey{"r", "m", string(rune('a' + i))}
		if err := s.Admit(k, "A", big, time.Minute, secretT0); err != nil {
			t.Fatal(i, err)
		}
	}
	if err := s.Admit(secretKey{"r", "m", "zz"}, "A", []byte("x"), time.Minute, secretT0); !errors.Is(err, errSecretBudget) {
		t.Fatalf("%v", err)
	}
	if len(s.entries) != n {
		t.Fatal("a live secret was evicted")
	}
	if err := s.Admit(secretKey{"r", "fresh", "zz"}, "A", []byte("x"), time.Minute, secretT0.Add(time.Minute)); err != nil {
		t.Fatalf("expired entries did not free the budget: %v", err)
	}
	if err := s.Admit(secretKey{"r", "m", "big"}, "A", make([]byte, wire.SecretMaxBytes+1), time.Minute, secretT0); !errors.Is(err, errSecretTooLarge) {
		t.Fatalf("%v", err)
	}
	if err := s.Admit(secretKey{"r", "m", "nil"}, "A", nil, time.Minute, secretT0); !errors.Is(err, errSecretEmpty) {
		t.Fatalf("%v", err)
	}
}

func TestTheBytesReturnedAreCopiesAndTheCallersBytesAreNotKept(t *testing.T) {
	t.Parallel()
	s := newSecretRAM()
	in := []byte("pw")
	_ = s.Hold(secretK, "A", []string{"B"}, in, time.Minute, secretT0)
	in[0] = 'X'
	got, _ := s.Take(secretK, secretT0)
	got[1] = 'Y'
	srv, _, _ := s.Serve(secretK, "B", secretT0)
	srv[0] = 'Z'
	if again, _ := s.Take(secretK, secretT0); string(again) != "pw" {
		t.Fatalf("store changed: %q", again)
	}
}

func TestListShowsMetadataAndNeverTheBytes(t *testing.T) {
	t.Parallel()
	s := newSecretRAM()
	_ = s.Hold(secretK, "A", []string{"B"}, []byte("hunter2-secret"), time.Minute, secretT0)
	s.Mark(secretK, secretPutAttempted, "B", secretT0)
	l := s.List(secretT0)
	if len(l) != 1 || l[0].Key != secretK || l[0].Role != secretAuthor || len(l[0].Events) != 1 {
		t.Fatalf("%+v", l)
	}
	if bytes.Contains([]byte(fmtAny(l)), []byte("hunter2")) {
		t.Fatal("list shows the secret")
	}
	l[0].Allowed[0] = "X"
	if s.entries[secretK].allowed[0] != "B" {
		t.Fatal("list aliases the allowed list")
	}
}

func TestTheEventLogOfASecretIsBounded(t *testing.T) {
	t.Parallel()
	s := newSecretRAM()
	_ = s.Hold(secretK, "A", []string{"B"}, []byte("pw"), time.Hour, secretT0)
	for i := 0; i < 3*secretMaxEvents; i++ {
		s.Mark(secretK, secretPutAttempted, "B", secretT0.Add(time.Duration(i)))
	}
	if n := len(s.List(secretT0)[0].Events); n != secretMaxEvents {
		t.Fatalf("%d events", n)
	}
}

func TestTwoAdmitsOfTheSameSecretAtOnceCountItOnce(t *testing.T) {
	t.Parallel()
	s := newSecretRAM()
	var wg sync.WaitGroup
	var ok atomic.Int32
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s.Admit(secretK, "A", []byte("pw"), time.Minute, secretT0) == nil {
				ok.Add(1)
			}
			s.Take(secretK, secretT0)
		}()
	}
	wg.Wait()
	if s.used != 2 || len(s.entries) != 1 || ok.Load() != 16 {
		t.Fatalf("used %d entries %d ok %d", s.used, len(s.entries), ok.Load())
	}
}

func TestRandomOperationsKeepTheBudgetExactAndNeverResurrectOrExtend(t *testing.T) {
	t.Parallel()
	for seed := int64(1); seed <= 40; seed++ {
		rng := rand.New(rand.NewSource(seed))
		s := newSecretRAM()
		now := secretT0
		dead := map[secretMsg]time.Time{}
		expiry := map[secretKey]time.Time{}
		for i := 0; i < 400; i++ {
			now = now.Add(time.Duration(rng.Intn(120)) * time.Second)
			k := secretKey{"r", string(rune('a' + rng.Intn(4))), string(rune('a' + rng.Intn(3)))}
			data := make([]byte, 1+rng.Intn(wire.SecretMaxBytes))
			switch rng.Intn(7) {
			case 0:
				_ = s.Hold(k, "A", []string{"B"}, data, time.Duration(rng.Intn(3600))*time.Second, now)
			case 1, 2:
				err := s.Admit(k, "A", data, time.Duration(rng.Intn(3600))*time.Second, now)
				if t0, d := dead[secretMsg{k.Room, k.Msg}]; d && now.Before(t0) && err == nil {
					t.Fatalf("seed %d: admitted after invalidate", seed)
				}
			case 3:
				s.Invalidate(k.Room, k.Msg, now)
				dead[secretMsg{k.Room, k.Msg}] = now.Add(secretMaxTTL)
			case 4:
				s.Sweep(now)
			case 5:
				if _, ok := s.Take(k, now); ok {
					if e := s.entries[k]; e == nil || !now.Before(e.expires) {
						t.Fatalf("seed %d: took an expired secret", seed)
					}
				}
			case 6:
				s.Serve(k, "B", now)
			}
			if e := s.entries[k]; e != nil {
				if prev, seen := expiry[k]; seen && !e.expires.Equal(prev) && now.Before(prev) {
					t.Fatalf("seed %d: expiry changed from %v to %v", seed, prev, e.expires)
				}
				expiry[k] = e.expires
			} else {
				delete(expiry, k)
			}
			if s.used != sumHeld(s) || s.used > secretRAMBudget || len(s.entries) > secretMaxEntries {
				t.Fatalf("seed %d: used %d sum %d", seed, s.used, sumHeld(s))
			}
		}
	}
}

func fmtAny(v any) string { return fmt.Sprintf("%+v", v) }

func TestAnExpiredSecretCannotBeAdmittedAgainAtItsExpiry(t *testing.T) {
	t.Parallel()
	s := newSecretRAM()
	if err := s.Admit(secretK, "A", []byte("pw"), time.Minute, secretT0); err != nil {
		t.Fatal(err)
	}
	at := secretT0.Add(time.Minute)
	if err := s.Admit(secretK, "A", []byte("pw"), time.Hour, at); !errors.Is(err, errSecretRevoked) {
		t.Fatalf("renewed: %v", err)
	}
	if _, ok := s.Take(secretK, at); ok {
		t.Fatal("taken after renewal attempt")
	}
	h := newSecretRAM()
	_ = h.Hold(secretK, "A", []string{"B"}, []byte("pw"), time.Minute, secretT0)
	if _, ok := h.Take(secretK, at); ok {
		t.Fatal("taken")
	}
	if err := h.Admit(secretK, "A", []byte("pw"), time.Hour, at); !errors.Is(err, errSecretRevoked) {
		t.Fatalf("renewed after a lazy drop: %v", err)
	}
}

func fillTombs(s *secretRAM, now time.Time) {
	for i := 0; i < secretMaxTombs; i++ {
		s.Invalidate("r", fmt.Sprintf("m%d", i), now.Add(time.Duration(i)))
	}
}

func TestAFullTombstoneTableNeverForgetsAWithdrawalAndRefusesNewSecrets(t *testing.T) {
	t.Parallel()
	s := newSecretRAM()
	fillTombs(s, secretT0)
	late := secretT0.Add(time.Hour)
	if err := s.Admit(secretKey{"r", "m0", "s"}, "A", []byte("x"), time.Hour, late); !errors.Is(err, errSecretRevoked) {
		t.Fatalf("delayed admit of an early withdrawal: %v", err)
	}
	s.Invalidate("r", "m5", late)
	if len(s.tombs) != secretMaxTombs {
		t.Fatalf("%d tombstones", len(s.tombs))
	}
	if err := s.Admit(secretKey{"r", "m0", "s"}, "A", []byte("x"), time.Hour, late); !errors.Is(err, errSecretRevoked) {
		t.Fatalf("a tombstone was dropped: %v", err)
	}
	fresh := secretKey{"r", "new", "s"}
	if err := s.Admit(fresh, "A", []byte("x"), time.Hour, late); !errors.Is(err, errSecretTombsFull) {
		t.Fatalf("admit while full: %v", err)
	}
	if err := s.Hold(fresh, "A", nil, []byte("x"), time.Hour, late); !errors.Is(err, errSecretTombsFull) {
		t.Fatalf("hold while full: %v", err)
	}
	s.Invalidate("r", "extra", late)
	if len(s.tombs) != secretMaxTombs+1 {
		t.Fatal("invalidate must always record")
	}
	after := secretT0.Add(secretMaxTTL + 2*secretMaxTombs*time.Second + time.Hour)
	if err := s.Admit(fresh, "A", []byte("x"), time.Hour, after); err != nil {
		t.Fatalf("admit after the tombstones ended: %v", err)
	}
}

func TestASecretIsRefusedForTooManyRecipients(t *testing.T) {
	t.Parallel()
	s := newSecretRAM()
	many := make([]string, secretMaxRecipients+1)
	if err := s.Hold(secretK, "A", many, []byte("x"), time.Minute, secretT0); !errors.Is(err, errSecretRecipients) {
		t.Fatalf("%v", err)
	}
	if err := s.Hold(secretK, "A", many[:secretMaxRecipients], []byte("x"), time.Minute, secretT0); err != nil {
		t.Fatal(err)
	}
}

func TestTheStoreIsAllocatedOnlyWhenSecretsAreOn(t *testing.T) {
	t.Parallel()
	if m := NewMachine(nil, secretTestKey(t), MachineOpts{}); m.secrets != nil {
		t.Fatal("store allocated with secrets off")
	}
	if m := NewMachine(nil, secretTestKey(t), MachineOpts{Secrets: true}); m.secrets == nil {
		t.Fatal("no store with secrets on")
	}
}

func secretTestKey(t *testing.T) *core.PrivateKey {
	t.Helper()
	k, err := core.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	return k
}
