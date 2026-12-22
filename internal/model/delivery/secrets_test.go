package delivery

import (
	"math/rand"
	"testing"
)

func TestSecretsNeverBreakTheFiveRulesUnderRandomSchedules(t *testing.T) {
	t.Parallel()
	ids := []MachineID{"A", "B", "C", "D"}
	for seed := int64(0); seed < 2000; seed++ {
		rng := rand.New(rand.NewSource(seed))
		w := NewSecretWorld("A", ids[1:]...)
		w.Send([]MachineID{"B", "C"}, 1+rng.Intn(SecretBudget), 5+rng.Intn(60))
		var trace []string
		for step := 0; step < 80; step++ {
			m := ids[rng.Intn(len(ids))]
			switch op := rng.Intn(13); op {
			case 0, 1:
				w.Push(m)
				trace = append(trace, "push "+string(m))
			case 2, 3:
				w.Deliver()
				trace = append(trace, "deliver")
			case 4, 5:
				w.Fetch(m)
				trace = append(trace, "fetch "+string(m))
			case 6, 7:
				w.Pull(m)
				trace = append(trace, "pull "+string(m))
			case 8:
				w.Withdraw()
				trace = append(trace, "withdraw")
			case 9:
				w.Remove(m)
				trace = append(trace, "remove "+string(m))
			case 10:
				w.Restart(m)
				trace = append(trace, "restart "+string(m))
			case 11:
				w.Cut(m, rng.Intn(2) == 0)
				trace = append(trace, "cut "+string(m))
			case 12:
				w.Advance(1 + rng.Intn(15))
				w.Tick()
				trace = append(trace, "advance")
			}
			if v := w.Violation(); v != "" {
				t.Fatalf("seed %d: %s after %v", seed, v, trace)
			}
		}
	}
}

func TestAPutOvertakenByTheWithdrawalIsNotKept(t *testing.T) {
	t.Parallel()
	w := NewSecretWorld("A", "B")
	w.Send([]MachineID{"B"}, 1, 30)
	w.Pull("B")
	w.Push("B")
	w.Withdraw()
	w.Pull("B")
	w.Deliver()
	if w.Readable("B") || w.Readable("A") {
		t.Fatal("a withdrawn secret is readable")
	}
}

func TestADuplicateGetAndPutKeepOneCopyWithTheFirstExpiry(t *testing.T) {
	t.Parallel()
	w := NewSecretWorld("A", "B")
	w.Send([]MachineID{"B"}, 1, 30)
	w.Pull("B")
	w.Push("B")
	w.Fetch("B")
	w.Advance(10)
	w.Deliver()
	w.Advance(19)
	if !w.Readable("B") {
		t.Fatal("not readable inside the lifetime")
	}
	w.Advance(1)
	if w.Readable("B") {
		t.Fatal("a late duplicate extended the lifetime")
	}
}

func TestARestartDropsEveryCopyAndAnUnlistedMachineStaysWithoutOne(t *testing.T) {
	t.Parallel()
	w := NewSecretWorld("A", "B", "C")
	w.Send([]MachineID{"B"}, 1, 30)
	w.Pull("B")
	w.Pull("C")
	w.Fetch("B")
	w.Fetch("C")
	if !w.Readable("B") || w.Readable("C") {
		t.Fatal("delivery to the listed machine only")
	}
	w.Restart("B")
	if w.Readable("B") {
		t.Fatal("restart kept the secret")
	}
	w.Fetch("B")
	if !w.Readable("B") {
		t.Fatal("the restarted machine cannot fetch again")
	}
	w.Restart("A")
	if w.Readable("A") {
		t.Fatal("the author kept it across a restart")
	}
}

func TestARemovedMemberLosesTheSecretAtTheNextPull(t *testing.T) {
	t.Parallel()
	w := NewSecretWorld("A", "B")
	w.Send([]MachineID{"B"}, 1, 30)
	w.Pull("B")
	w.Fetch("B")
	w.Remove("B")
	w.Fetch("B")
	w.Pull("B")
	if w.Readable("B") {
		t.Fatal("a removed member still reads")
	}
}

func TestAPutDelayedInTransitExpiresAtReceiptPlusTheRemainingTimeAndNeverMore(t *testing.T) {
	t.Parallel()
	w := NewSecretWorld("A", "B")
	w.Send([]MachineID{"B"}, 1, 30)
	w.Pull("B")
	w.Advance(5)
	w.Push("B")
	w.Advance(10)
	w.Deliver()
	w.Advance(24)
	if !w.Readable("B") {
		t.Fatal("expired before receipt plus the remaining 25")
	}
	w.Push("B")
	w.Deliver()
	w.Advance(1)
	if w.Readable("B") || w.Violation() != "" {
		t.Fatalf("a duplicate extended the expiry or broke a rule: %q", w.Violation())
	}
}

func TestTwoQueuedPushesDeliveredAtDifferentTimesExpireAtTheFirstDeadline(t *testing.T) {
	t.Parallel()
	w := NewSecretWorld("A", "B")
	w.Send([]MachineID{"B"}, 1, 30)
	w.Pull("B")
	w.Push("B")
	w.Advance(5)
	w.Push("B")
	w.Advance(5)
	w.Deliver()
	w.Advance(29)
	if !w.Readable("B") {
		t.Fatal("expired before receipt plus the remaining 30")
	}
	w.Advance(6)
	w.Deliver()
	if w.Readable("B") || w.Violation() != "" {
		t.Fatalf("the second push extended or revived the copy: %q", w.Violation())
	}
}
