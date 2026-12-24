package delivery

import "testing"

func wait(t *testing.T, w *World, p, s MachineID) *waiting {
	t.Helper()
	return must(w.Wait(p, s))
}

func TestAWaitIsAnsweredWithTheNewMessageItself(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	x := wait(t, w, "B", "A")
	id := send(t, w, "A", "B", "hello")
	r := must(w.Answer(x, 0, false))
	if r.Stored != 1 || !r.Closed || !holdsText(w, "B", id) {
		t.Fatalf("%+v; want the message stored and the wait closed", r)
	}
	if _, ok := w.Machine("B").st.obs["A"]; !ok {
		t.Fatal("B knows that A holds what it holds and did not note it")
	}
}

func TestAPushedRecordThatIsRefusedIsNotPushedAgain(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	w.FutureSlack = Day
	x := wait(t, w, "B", "A")
	w.SetSkew("A", 3*Day)
	bad := send(t, w, "A", "B", "ahead")
	w.SetSkew("A", 0)
	r := must(w.Answer(x, 0, false))
	if r.Refused != 1 || r.Closed {
		t.Fatalf("%+v; want one refusal and the wait open", r)
	}
	for i := 0; i < 3; i++ {
		x = wait(t, w, "B", "A")
		send(t, w, "A", "B", "later")
		for _, id := range must(w.Answer(x, 0, false)).Pushed {
			if id == bad {
				t.Fatal("the refused record was pushed again")
			}
		}
	}
	w.Advance(3 * Day)
	pull(t, w, "B", "A")
	if n := len(w.Machine("B").st.recs); n != 4 {
		t.Fatalf("B holds %d records after an ordinary pull, want 4", n)
	}
}

func TestAMembershipChangeDuringAWaitStopsThePush(t *testing.T) {
	t.Parallel()
	w := room("A", "B", "C")
	x := wait(t, w, "B", "A")
	send(t, w, "A", "C", "x")
	must(w.Admit("D", "A", false, "d"))
	if r := must(w.Answer(x, 0, false)); !r.Plain || len(r.Pushed) != 0 {
		t.Fatalf("%+v; want an answer without records", r)
	}
	x = wait(t, w, "B", "A")
	send(t, w, "A", "C", "y")
	must(0, w.Remove("B", "A"))
	if r, err := w.Answer(x, 0, false); err == nil || len(r.Pushed) != 0 {
		t.Fatalf("a removed machine was answered: %+v", r)
	}
}

func TestAPushThatIsLostOrCutIsMadeGoodByAnOrdinaryPull(t *testing.T) {
	t.Parallel()
	for _, lost := range []bool{true, false} {
		w := room("A", "B")
		x := wait(t, w, "B", "A")
		send(t, w, "A", "B", "1")
		send(t, w, "A", "B", "2")
		if r := must(w.Answer(x, 1, lost)); r.Closed || r.Sent != 1 {
			t.Fatalf("lost %v: %+v", lost, r)
		}
		pull(t, w, "B", "A")
		if n := len(w.Machine("B").st.recs); n != 2 {
			t.Fatalf("lost %v: B holds %d records, want 2", lost, n)
		}
	}
}

// Text that a machine lacked reaches a waiting machine that lacks it too as soon as the first one gets it.
func TestAWaitIsAnsweredWithTextThatWasMissing(t *testing.T) {
	t.Parallel()
	w := room("A", "B", "C")
	id := send(t, w, "A", "C", "x")
	w.tamper = func(_ MachineID, it wire) wire {
		it.body, it.hasBody = "", false
		return it
	}
	pull(t, w, "B", "A")
	pull(t, w, "C", "B")
	w.tamper = nil
	x := wait(t, w, "C", "B")
	pull(t, w, "B", "A")
	if r := must(w.Answer(x, 0, false)); !r.Closed || !holdsText(w, "C", id) {
		t.Fatalf("%+v; want the text", r)
	}
}

func TestWhatIsSentBetweenAPushAndTheNextWaitGoesWithTheNextPush(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	x := wait(t, w, "B", "A")
	send(t, w, "A", "B", "1")
	if r := must(w.Answer(x, 0, false)); !r.Closed {
		t.Fatalf("%+v; want the wait closed", r)
	}
	id := send(t, w, "A", "B", "2")
	x = wait(t, w, "B", "A")
	if r := must(w.Answer(x, 0, false)); r.Stored != 1 || !r.Closed || !holdsText(w, "B", id) {
		t.Fatalf("%+v; want the second message pushed too", r)
	}
}
