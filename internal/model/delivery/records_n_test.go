package delivery

import (
	"errors"
	"testing"
)

func TestAHandledReportOfAnExpiredMessageWithALiveReplacementNeedsItShownOnlyAfterAConfirmedRead(t *testing.T) {
	t.Parallel()
	w := levelRoom()
	read := post(w, Msg{Body: "v0", To: []Addr{{"A", "a"}}})
	listed := post(w, Msg{Body: "w0", To: []Addr{{"A", "b"}}})
	pull(t, w, "A", "B")
	readAs(t, w, "A", "a")
	must(w.List("A", "b"))
	w.Advance(Retention - 3*Hour)
	must(w.Replace("B", "x", read, "v1"))
	must(w.Replace("B", "x", listed, "w1"))
	pull(t, w, "A", "B")
	w.Advance(3 * Hour)

	if _, err := w.Handle("A", "a", read); !errors.Is(err, ErrNotAllow) {
		t.Fatalf("handled with only the expired text confirmed: %v, want not allowed", err)
	}
	wantTexts(t, must(w.List("A", "a")).Entries, "replaced:v1")
	must(w.Handle("A", "a", read))

	wantTexts(t, must(w.List("A", "b")).Entries, "expired:")
	th := w.Thread("A", listed)
	wantTexts(t, th, "expired:")
	if err := w.Showed("A", "b", th); err != nil {
		t.Fatal(err)
	}
	must(w.Handle("A", "b", listed))
}
