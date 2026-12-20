package node

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/wallter/a2p2/internal/display"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/wallter/a2p2/internal/store"
)

func TestFitPageTakesTheLongestPrefixThatFitsAndNeverSkipsTheFirst(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(70, 3))
	for i := 0; i < 5000; i++ {
		count := r.IntN(40)
		sizes := make([]int, count+1)
		sizes[0] = 200 + r.IntN(100)
		for k := 1; k <= count; k++ {
			sizes[k] = sizes[k-1] + 1 + r.IntN([]int{50, 2000, 50000}[r.IntN(3)])
		}
		max := MinInboxBytes + r.IntN(MaxInboxBytes-MinInboxBytes+1)
		calls := 0
		n, need := FitPage(count, max, func(n int) int { calls++; return sizes[n] })
		want := 0
		for want < count && sizes[want+1] <= max {
			want++
		}
		if n != want {
			t.Fatalf("sizes %v max %d: %d, want %d", sizes, max, n, want)
		}
		if wantNeed := 0; n == 0 && count > 0 {
			wantNeed = sizes[1]
			if need != wantNeed {
				t.Fatalf("need %d, want %d", need, wantNeed)
			}
		}
		if calls > 16 {
			t.Fatalf("%d sizes measured for %d entries", calls, count)
		}
	}
}

func pageSize(v InboxView) int {
	n := 200 + len(fmt.Sprint(v.More)) + 100*len(v.LevelsSet)
	for _, e := range v.Entries {
		n += 150 + len(e.Text)
		if e.TextCut > 0 {
			n += 100 + len(fmt.Sprint(e.TextCut))
		}
	}
	return n
}

func TestAPageCutByItsBudgetKeepsNoReceiptOfTheRest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice, bob, carol := e.agent("alice"), e.agent("bob"), e.agent("carol")
	for _, id := range []string{alice, carol} {
		if _, err := e.s.Levels(ctx, id, "", store.LevelAll); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 10; i++ {
		e.send(SendInput{Agent: bob, Text: fmt.Sprintf("m%d %s", i, strings.Repeat("x", 300))})
	}
	all := e.inbox(alice)
	o := InboxOpts{MaxBytes: 1500, Size: pageSize}
	v, err := e.s.Inbox(ctx, alice, "", o)
	if err != nil || len(v.Entries) != 2 || v.More != 8 {
		t.Fatalf("page %d more %d %v", len(v.Entries), v.More, err)
	}

	v, err = e.s.Inbox(ctx, carol, "", o)
	if err != nil || len(v.Entries) != 2 {
		t.Fatalf("carol's page %d %v", len(v.Entries), err)
	}
	var reads []store.Read
	for _, x := range all {
		reads = append(reads, store.Read{Key: x.Key, Version: x.Version})
	}
	res, err := e.s.Seen(ctx, carol, reads)
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range res {
		if r.Confirmed != (i < 2) || !r.Confirmed && r.Reason != SeenNotShown {
			t.Fatalf("entry %d confirmed %v (%s), want only the page's two", i, r.Confirmed, r.Reason)
		}
	}
	v, err = e.s.Inbox(ctx, carol, "", InboxOpts{Limit: 3, MaxBytes: MaxInboxBytes, Size: pageSize})
	if err != nil || len(v.Entries) != 3 || v.Entries[0].Text[:2] != "m2" || v.More != 5 {
		t.Fatalf("next page %d more %d %v", len(v.Entries), v.More, err)
	}
	for _, bad := range []InboxOpts{{MaxBytes: MinInboxBytes - 1, Size: pageSize}, {MaxBytes: MaxInboxBytes + 1, Size: pageSize}} {
		if _, err := e.s.Inbox(ctx, carol, "", bad); !isUser(err) {
			t.Fatalf("max_bytes %d: %v", bad.MaxBytes, err)
		}
	}
	if _, err := e.s.Inbox(ctx, carol, "", InboxOpts{MaxBytes: 1000}); err == nil || isUser(err) {
		t.Fatalf("a budget without a size: %v", err)
	}
	if _, err := e.s.Inbox(ctx, carol, "", InboxOpts{MaxBytes: 600, Size: pageSize}); !isUser(err) {
		t.Fatalf("the first does not fit: %v", err)
	}
}

func refusedFor(t *testing.T, err error) string {
	t.Helper()
	ue, ok := err.(*UserError)
	if !ok || ue.CodeOf() != ErrorTooLarge {
		t.Fatalf("want too_large, got %v", err)
	}
	return ue.Msg
}

func TestAReadThatSetsALevelAndIsRefusedForItsBudgetChangesNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	if _, err := e.s.Levels(ctx, alice, "", store.LevelAll); err != nil {
		t.Fatal(err)
	}
	to := []string{alice}
	big := e.send(SendInput{Agent: bob, To: to, Text: strings.Repeat("b", 2000)})
	e.send(SendInput{Agent: bob, Text: "room-wide, not marked"})
	levelOf := func() string {
		t.Helper()
		ls, err := e.s.Levels(ctx, alice, "", "")
		if err != nil {
			t.Fatal(err)
		}
		return ls[0].Level
	}
	_, err := e.s.Inbox(ctx, alice, "", InboxOpts{Level: store.LevelAddressed, MaxBytes: 1000, Size: pageSize})
	if msg := refusedFor(t, err); !strings.Contains(msg, "this page stays unread") || strings.Contains(msg, "level was set") {
		t.Fatalf("refusal %q", msg)
	}
	if l := levelOf(); l != store.LevelAll {
		t.Fatalf("level %s after a refused read, want all", l)
	}
	if sk, err := e.s.Skipped(ctx, alice, "", "", 0); err != nil || len(sk) != 0 {
		t.Fatalf("skipped after a refused read: %d %v", len(sk), err)
	}
	if res, err := e.s.Seen(ctx, alice, []store.Read{{Key: big.ID, Version: big.ID}}); err != nil || res[0].Confirmed {
		t.Fatalf("a refused read kept a receipt: %+v %v", res, err)
	}

	for _, l := range []string{"r1", "r2", "r3"} {
		if _, err := e.s.CreateRoom(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
	_, err = e.s.Inbox(ctx, alice, "", InboxOpts{Level: store.LevelNone, MaxBytes: MinInboxBytes, Size: pageSize})
	if msg := refusedFor(t, err); !strings.Contains(msg, "4 rooms") || !strings.Contains(msg, "a call of its own") {
		t.Fatalf("refusal %q", msg)
	}
	if l := levelOf(); l != store.LevelAll {
		t.Fatalf("level %s after a refused read, want all", l)
	}

	v, err := e.s.Inbox(ctx, alice, "", InboxOpts{Level: store.LevelAddressed, MaxBytes: 4000, Size: pageSize})
	if err != nil || len(v.Entries) != 1 || v.Entries[0].ID != big.ID || len(v.LevelsSet) != 4 || v.More != 0 {
		t.Fatalf("page %d more %d levels %d %v", len(v.Entries), v.More, len(v.LevelsSet), err)
	}
	if l := levelOf(); l != store.LevelAddressed {
		t.Fatalf("level %s, want addressed", l)
	}
	if res, err := e.s.Seen(ctx, alice, []store.Read{{Key: big.ID, Version: big.ID}}); err != nil || !res[0].Confirmed {
		t.Fatalf("the page's entry: %+v %v", res, err)
	}
	if sk, err := e.s.Skipped(ctx, alice, "", "", 0); err != nil || len(sk) != 1 {
		t.Fatalf("skipped: %d %v", len(sk), err)
	}
}

func escapedSize(v InboxView) int {
	n := 300 + len(fmt.Sprint(v.More))
	for _, e := range v.Entries {
		b, _ := json.Marshal(display.EscapeDisplayText(e.Text))
		n += 3 * len(b)
		if e.TextCut > 0 {
			n += 150 + len(fmt.Sprint(e.TextCut))
		}
	}
	return n
}

func TestAnOldestEntryLargerThanAnyBudgetIsCutBetweenCharacters(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	if _, err := e.s.Levels(ctx, alice, "", store.LevelAll); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for b.Len() < 16000 {
		b.WriteString("é\x7f😀\u200bx")
	}
	sent := e.send(SendInput{Agent: bob, Text: b.String()})
	e.send(SendInput{Agent: bob, Text: "after it"})
	_, err := e.s.Inbox(ctx, alice, "", InboxOpts{MaxBytes: MaxInboxBytes - 1, Size: escapedSize})
	if msg := refusedFor(t, err); !strings.Contains(msg, fmt.Sprintf("max_bytes %d to read it with its text cut", MaxInboxBytes)) {
		t.Fatalf("refusal %q", msg)
	}
	v, err := e.s.Inbox(ctx, alice, "", InboxOpts{MaxBytes: MaxInboxBytes, Size: escapedSize})
	if err != nil || len(v.Entries) != 1 || v.More != 1 {
		t.Fatalf("page %d more %d %v", len(v.Entries), v.More, err)
	}
	c := v.Entries[0]
	if !utf8.ValidString(c.Text) || !strings.HasPrefix(b.String(), c.Text) || len(c.Text) == 0 || len(c.Text) >= b.Len() {
		t.Fatalf("cut text of %d bytes, not a start of the text between characters", len(c.Text))
	}
	if got := escapedSize(v); got > MaxInboxBytes {
		t.Fatalf("result %d bytes over %d", got, MaxInboxBytes)
	}
	full, _ := json.Marshal(display.EscapeDisplayText(b.String()))
	cut, _ := json.Marshal(display.EscapeDisplayText(c.Text))
	if c.TextCut != 3*(len(full)-len(cut)) {
		t.Fatalf("text_cut %d, want %d", c.TextCut, 3*(len(full)-len(cut)))
	}

	_, w := utf8.DecodeRuneInString(b.String()[len(c.Text):])
	longer := c
	longer.Text = b.String()[:len(c.Text)+w]
	if escapedSize(InboxView{Entries: []Entry{longer}, More: 2}) <= MaxInboxBytes {
		t.Fatalf("the cut leaves out a character that fits")
	}
	if res, err := e.s.Seen(ctx, alice, []store.Read{{Key: c.Key, Version: c.Version}}); err != nil || !res[0].Confirmed || c.Key != sent.ID {
		t.Fatalf("the cut entry: %+v %v", res, err)
	}
}

func TestMessagesThatExpireBetweenPagesComeAsExpiredInTheNextPages(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	at := time.Now()
	e.now = func() time.Time { return at }
	e.restart()
	alice, bob := e.agent("alice"), e.agent("bob")
	if _, err := e.s.Levels(ctx, alice, "", store.LevelAll); err != nil {
		t.Fatal(err)
	}
	sent := map[string]bool{}
	for i := 0; i < 6; i++ {
		sent[e.send(SendInput{Agent: bob, Text: fmt.Sprintf("m%d %s", i, strings.Repeat("x", 300))}).ID] = true
	}
	o := InboxOpts{MaxBytes: 1500, Size: pageSize}
	kinds := map[string]string{}
	for calls := 0; calls < 10; calls++ {
		if calls == 1 {
			at = at.Add(store.Retention + time.Hour)
		}
		v, err := e.s.Inbox(ctx, alice, "", o)
		if err != nil {
			t.Fatal(err)
		}
		if len(v.Entries) == 0 {
			break
		}
		var reads []store.Read
		for _, x := range v.Entries {
			if _, dup := kinds[x.ID]; dup {
				t.Fatalf("%s shown twice", x.ID)
			}
			kinds[x.ID] = x.Kind
			reads = append(reads, store.Read{Key: x.Key, Version: x.Version})
		}
		res, err := e.s.Seen(ctx, alice, reads)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range res {
			if !r.Confirmed {
				t.Fatalf("%s not confirmed: %s", r.Key, r.Reason)
			}
		}
		if left := len(sent) - len(kinds); v.More != left {
			t.Fatalf("more %d, want %d", v.More, left)
		}
	}
	expired := 0
	for id := range sent {
		switch kinds[id] {
		case EntryMessage:
		case EntryExpired:
			expired++
		default:
			t.Fatalf("%s came as %q", id, kinds[id])
		}
	}
	if expired != len(sent)-2 {
		t.Fatalf("%d expired, want %d: the first page held two", expired, len(sent)-2)
	}
}

func growingSize(e *surfEnv, extra int) func(InboxView) int {
	grown := false
	e.s.waiting = func() { grown = true }
	return func(v InboxView) int {
		if grown {
			return pageSize(v) + extra
		}
		return pageSize(v)
	}
}

func TestAWaitThatEndsWithNothingStaysWithinItsBudget(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice := e.agent("alice")
	o := InboxOpts{Wait: 150 * time.Millisecond, MaxBytes: MinInboxBytes, Size: growingSize(e, 400)}
	_, err := e.s.Inbox(ctx, alice, "", o)
	if msg := refusedFor(t, err); !strings.Contains(msg, "before any message") {
		t.Fatalf("refusal %q", msg)
	}
	e.s.waiting = nil
	if v, err := e.s.Inbox(ctx, alice, "", InboxOpts{Wait: 50 * time.Millisecond, MaxBytes: MinInboxBytes, Size: pageSize}); err != nil || len(v.Entries) != 0 {
		t.Fatalf("a wait within its budget: %d %v", len(v.Entries), err)
	}
}

func TestAReadThatSetsALevelAndWaitsStaysWithinItsBudget(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice := e.agent("alice")
	o := InboxOpts{Level: store.LevelAddressed, Wait: 150 * time.Millisecond, MaxBytes: 600, Size: growingSize(e, 400)}
	_, err := e.s.Inbox(ctx, alice, "", o)
	if msg := refusedFor(t, err); !strings.Contains(msg, "the level was set") {
		t.Fatalf("refusal %q", msg)
	}
}

func TestLevelsThatLeaveNoRoomForTheFirstEntrySayToSetTheLevelAlone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	big := e.send(SendInput{Agent: bob, To: []string{alice}, Text: strings.Repeat("b", 16000)})
	size := func(v InboxView) int {
		n := pageSize(v)
		if len(v.LevelsSet) > 0 {
			n += MaxInboxBytes - 400
		}
		return n
	}
	_, err := e.s.Inbox(ctx, alice, "", InboxOpts{Level: store.LevelAll, MaxBytes: MaxInboxBytes, Size: size})
	if msg := refusedFor(t, err); !strings.Contains(msg, "a call of its own") || !strings.Contains(msg, "the level is unchanged") {
		t.Fatalf("refusal %q", msg)
	}
	if ls, err := e.s.Levels(ctx, alice, "", ""); err != nil || ls[0].Level != store.LevelAddressed {
		t.Fatalf("level after a refused read: %+v %v", ls, err)
	}
	v, err := e.s.Inbox(ctx, alice, "", InboxOpts{MaxBytes: MaxInboxBytes, Size: size})
	if err != nil || len(v.Entries) != 1 || v.Entries[0].ID != big.ID || v.Entries[0].TextCut != 0 {
		t.Fatalf("without the level: %d %v", len(v.Entries), err)
	}
}

func TestAnOldestEntryLargerThanTheReadersCeilingIsCutAtIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	if _, err := e.s.Levels(ctx, alice, "", store.LevelAll); err != nil {
		t.Fatal(err)
	}
	text := strings.Repeat("\u200b", 1000)
	sent := e.send(SendInput{Agent: bob, Text: text})
	e.send(SendInput{Agent: bob, Text: "after it"})
	if escapedSize(InboxView{Entries: []Entry{{Text: text}}}) > MaxInboxBytes {
		t.Fatal("the text does not fit the general ceiling")
	}
	_, err := e.s.Inbox(ctx, alice, "", InboxOpts{MaxBytes: 6999, Ceiling: 7000, Size: escapedSize})
	if msg := refusedFor(t, err); !strings.Contains(msg, "max_bytes 7000 to read it with its text cut") {
		t.Fatalf("refusal %q", msg)
	}
	if _, err := e.s.Inbox(ctx, alice, "", InboxOpts{MaxBytes: 7001, Ceiling: 7000, Size: escapedSize}); err == nil {
		t.Fatal("a budget above the ceiling was taken")
	}
	v, err := e.s.Inbox(ctx, alice, "", InboxOpts{MaxBytes: 7000, Ceiling: 7000, Size: escapedSize})
	if err != nil || len(v.Entries) != 1 || v.More != 1 || v.Entries[0].TextCut == 0 || len(v.Entries[0].Text) == 0 {
		t.Fatalf("page %d more %d %v", len(v.Entries), v.More, err)
	}
	if got := escapedSize(v); got > 7000 {
		t.Fatalf("result %d bytes over the ceiling 7000", got)
	}
	c := v.Entries[0]
	if res, err := e.s.Seen(ctx, alice, []store.Read{{Key: c.Key, Version: c.Version}}); err != nil || !res[0].Confirmed || c.Key != sent.ID {
		t.Fatalf("the cut entry: %+v %v", res, err)
	}
}

func TestAnEntryWhoseFieldsPassTheReadersCeilingComesAloneWithoutItsText(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	if _, err := e.s.Levels(ctx, alice, "", store.LevelAll); err != nil {
		t.Fatal(err)
	}
	sent := e.send(SendInput{Agent: bob, Text: "its fields are wide"})
	e.send(SendInput{Agent: bob, Text: "after it"})

	wide := func(v InboxView) int { return escapedSize(v) + 3000*len(v.Entries) }
	_, err := e.s.Inbox(ctx, alice, "", InboxOpts{MaxBytes: 1999, Ceiling: 2000, Size: wide})
	if msg := refusedFor(t, err); !strings.Contains(msg, "max_bytes 2000") {
		t.Fatalf("refusal %q", msg)
	}
	huge := func(v InboxView) int { return escapedSize(v) + 40000*len(v.Entries) }
	for _, o := range []InboxOpts{{MaxBytes: MaxInboxBytes, Size: huge}, {MaxBytes: 2000, Ceiling: 2000, Size: huge}} {
		if _, err := e.s.Inbox(ctx, alice, "", o); err == nil {
			t.Fatalf("an entry wider than the general ceiling was returned, ceiling %d", o.Ceiling)
		}
	}
	v, err := e.s.Inbox(ctx, alice, "", InboxOpts{MaxBytes: 2000, Ceiling: 2000, Size: wide})
	if err != nil || len(v.Entries) != 1 || v.More != 1 || v.Entries[0].Key != sent.ID || v.Entries[0].Text != "" || v.Entries[0].TextCut == 0 {
		t.Fatalf("page %+v %v", v.Entries, err)
	}
	if got := wide(v); got <= 2000 || got > MaxInboxBytes {
		t.Fatalf("result %d bytes", got)
	}
	if res, err := e.s.Seen(ctx, alice, []store.Read{{Key: sent.ID, Version: v.Entries[0].Version}}); err != nil || !res[0].Confirmed {
		t.Fatalf("seen %+v %v", res, err)
	}
}

func TestAnEntryArrivingDuringALevelReadsWaitComesWholeWithoutTheLevelList(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	size := func(v InboxView) int {
		n := pageSize(v)
		if len(v.LevelsSet) > 0 {
			n += 1500
		}
		return n
	}
	sendWhileWaiting := func(text string) <-chan Sent {
		c := make(chan Sent, 1)
		e.s.waiting = func() {
			go func() {
				s, err := e.s.Send(ctx, SendInput{Agent: bob, To: []string{alice}, Text: text})
				if err != nil {
					t.Error(err)
				}
				c <- s
			}()
		}
		return c
	}
	sentc := sendWhileWaiting(strings.Repeat("w", 400))
	v, err := e.s.Inbox(ctx, alice, "", InboxOpts{Level: store.LevelAddressed, Wait: 5 * time.Second, MaxBytes: 2000, Ceiling: 2000, Size: size})
	sent := <-sentc
	e.s.waiting = nil
	if err != nil || len(v.Entries) != 1 || v.Entries[0].ID != sent.ID || v.Entries[0].TextCut != 0 || len(v.Entries[0].Text) != 400 || len(v.LevelsSet) != 0 {
		t.Fatalf("page %+v levels %d: %v", v.Entries, len(v.LevelsSet), err)
	}
	if got := size(v); got > 2000 {
		t.Fatalf("result %d bytes over 2000", got)
	}
	if ls, err := e.s.Levels(ctx, alice, "", ""); err != nil || ls[0].Level != store.LevelAddressed {
		t.Fatalf("level %+v %v", ls, err)
	}
	if _, err := e.s.Seen(ctx, alice, []store.Read{{Key: v.Entries[0].Key, Version: v.Entries[0].Version}}); err != nil {
		t.Fatal(err)
	}

	sentc = sendWhileWaiting(strings.Repeat("x", 3000))
	v, err = e.s.Inbox(ctx, alice, "", InboxOpts{Level: store.LevelAddressed, Wait: 5 * time.Second, MaxBytes: 2000, Ceiling: 2000, Size: size})
	<-sentc
	e.s.waiting = nil
	if err != nil || len(v.Entries) != 1 || v.Entries[0].TextCut == 0 || len(v.Entries[0].Text) < 1000 || len(v.LevelsSet) != 0 || size(v) > 2000 {
		t.Fatalf("too large alone: %+v levels %d: %v", v.Entries, len(v.LevelsSet), err)
	}
}

func TestACeilingOutOfRangeIsRefusedAndAnErrorEchoesAShortInput(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice := e.agent("alice")
	for _, c := range []int{-1, 1, MinInboxBytes - 1, MaxInboxBytes + 1} {
		for _, mb := range []int{0, MinInboxBytes} {
			if _, err := e.s.Inbox(ctx, alice, "", InboxOpts{MaxBytes: mb, Ceiling: c, Size: pageSize}); err == nil {
				t.Fatalf("ceiling %d with max_bytes %d was taken", c, mb)
			}
		}
	}
	if _, err := e.s.Inbox(ctx, alice, "", InboxOpts{MaxBytes: 600, Ceiling: 599, Size: pageSize}); err == nil {
		t.Fatal("a ceiling under max_bytes was taken")
	}
	long := strings.Repeat("é", 40000)
	_, err := e.s.Inbox(ctx, alice, long, InboxOpts{})
	ue, ok := err.(*UserError)
	if !ok || len(ue.Msg) > MaxErrorEcho+100 || !utf8.ValidString(ue.Msg) || !strings.Contains(ue.Msg, "more bytes") {
		t.Fatalf("a room of %d bytes echoed: %v", len(long), err)
	}
}

func BenchmarkOversizedInboxPage(b *testing.B) {
	for _, tc := range []struct {
		name, text string
		extra      int
	}{
		{"ascii", strings.Repeat("x", 16384), 0},
		{"lines", strings.Repeat("output\t1\n", 1800), 0},
		{"mixed", strings.Repeat("a界🙂", 2048), 0},
		{"escaped", strings.Repeat("\x7f", 16384), 0},
		{"metadata", strings.Repeat("x", 16384), 5000},
	} {
		b.Run(tc.name, func(b *testing.B) {
			v := InboxView{Entries: []Entry{{Text: tc.text}}}
			o := InboxOpts{MaxBytes: 4096, Ceiling: 4096, Size: func(v InboxView) int {
				n := pageSize(v)
				if len(v.Entries) != 0 {
					text := v.Entries[0].Text
					n += tc.extra + len(display.EscapeDisplayText(text)) - len(text)
				}
				return n
			}}
			b.ReportAllocs()
			for b.Loop() {
				got, err := o.page(v, 1, false)
				if err != nil || len(got.Entries) != 1 || got.Entries[0].TextCut == 0 {
					b.Fatalf("expected a cut page: %v", err)
				}
			}
		})
	}
}

func TestOversizedPageMeasuresTheFullBodyOnce(t *testing.T) {
	t.Parallel()
	for _, text := range []string{strings.Repeat("x", 1024), strings.Repeat("é界🙂a", 103)} {

		const overhead = MinInboxBytes
		digits := len(fmt.Sprint(overhead + len(text)))
		for budget := overhead; budget < overhead+len(text); budget++ {
			full := 0
			o := InboxOpts{MaxBytes: budget, Ceiling: budget, Size: func(v InboxView) int {
				if len(v.Entries) == 0 {
					return 0
				}
				if v.Entries[0].Text == text {
					full++
				}
				n := overhead + len(v.Entries[0].Text)
				if cut := v.Entries[0].TextCut; cut > 0 {
					n += len(fmt.Sprint(cut))
				}
				return n
			}}
			v, err := o.page(InboxView{Entries: []Entry{{Text: text}}}, 1, false)
			if err != nil || len(v.Entries) != 1 || full != 1 {
				t.Fatalf("budget %d: %d full measurements, error %v", budget, full, err)
			}
			end := max(0, budget-overhead-digits)
			for !utf8.RuneStart(text[end]) {
				end--
			}
			if e := v.Entries[0]; e.Text != text[:end] || e.TextCut != len(text)-end {
				t.Fatalf("budget %d: prefix %d, omitted %d, want %d and %d", budget, len(e.Text), e.TextCut, end, len(text)-end)
			}
		}
	}
}

func TestFitPageStopsAtTheLastAvailableEntry(t *testing.T) {
	t.Parallel()
	size := func(n int) int { return 100 + n*n }
	for count := 0; count <= MaxInboxLimit; count++ {
		for limit := 0; limit <= count; limit++ {
			last := 0
			seen := make(map[int]bool)
			n, need := FitPage(count, size(limit), func(n int) int {
				if n < 1 || n > count || seen[n] {
					t.Fatalf("count %d limit %d: invalid or repeated probe %d", count, limit, n)
				}
				if limit == count && n != min(count, max(1, last*2)) {
					t.Fatalf("count %d: unnecessary probe %d after %d", count, n, last)
				}
				seen[n], last = true, n
				return size(n)
			})
			wantNeed := 0
			if count > 0 && limit == 0 {
				wantNeed = size(1)
			}
			if n != limit || need != wantNeed {
				t.Fatalf("count %d limit %d: got %d, need %d", count, limit, n, need)
			}
		}
	}
}

func TestFitPageChecksEstimatesAgainstMeasuredSizes(t *testing.T) {
	t.Parallel()

	const count = 200

	for _, spike := range []int{-1, 0, 1, 90, 152, 153, 154, 199} {
		size := func(n int) int {
			bytes := 200 + 200*n
			if spike < 0 {
				bytes += n * n / 3
			} else if spike > 0 && n >= spike {
				bytes += 16384
			}
			return bytes
		}
		for _, budget := range []int{size(128), 30800, 30999, 31000, size(count) - 1} {
			want := 0
			for want < count && size(want+1) <= budget {
				want++
			}
			var seen [count + 1]bool
			probes := 0
			got, _ := FitPage(count, budget, func(n int) int {
				probes++
				seen[n] = true
				return size(n)
			})
			if got != want || !seen[want] || !seen[want+1] {
				t.Fatalf("spike at %d, budget %d: got %d, want verified boundary %d", spike, budget, got, want)
			}

			if probes > 18 || (spike == 0 && probes > 11) {
				t.Fatalf("spike at %d, budget %d: %d probes", spike, budget, probes)
			}
		}
	}
}
