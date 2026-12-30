package node

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

func TestFetchReportsDownloadAndLocalCopySpaceAndReusesAVerifiedCopy(t *testing.T) {
	t.Parallel()
	for _, limit := range []string{"room", "machine"} {
		t.Run(limit, func(t *testing.T) {
			ns := filesNet(t, "a", "b")
			a, b := ns[0], ns[1]
			room := fileRoom(t, a, b)
			const data = "1234567"
			msg, sent := a.sendFiles(room, "alice", "with file", writeSource(t, "data.txt", data))
			sha := sent.Files[0].SHA384
			b.pullAll(room, a)
			b.tickFiles()
			b.inbox(room, "agent-b")
			base := usage(t, b, room) // the file list already occupies space
			budget := func(n int64) {
				n += base
				if limit == "room" {
					b.st.SetFileBudgets(n, 0)
				} else {
					b.st.SetFileBudgets(0, n)
				}
			}
			fetch := func(state, reason string) FetchResult {
				t.Helper()
				got, err := b.fetch(room, "agent-b", sha)
				if err != nil || got.State != state || got.Reason != reason {
					t.Fatalf("fetch = %+v, %v, want %s %q", got, err, state, reason)
				}
				return got
			}

			budget(6)
			fetch(FetchTooLarge, "the download needs 7 bytes, and this "+limit+" has 6 bytes free of "+sizeWords(base+6))
			if heldFor(t, b, room, sha, msg) != "" {
				t.Fatal("downloaded past the limit")
			}

			budget(10)
			fetch(FetchTooLarge, "the local copy needs 7 bytes, and this "+limit+" has 3 bytes free of "+sizeWords(base+10))
			if heldFor(t, b, room, sha, msg) == "" {
				t.Fatal("expected the verified file to be held")
			}

			budget(14)
			first := fetch(FetchHere, "")
			if got, err := os.ReadFile(first.Path); err != nil || string(got) != data {
				t.Fatalf("copy = %q, %v", got, err)
			}
			if again := fetch(FetchHere, ""); again.Path != first.Path {
				t.Fatal("did not reuse the copy when the budget was full")
			}
		})
	}
}

func TestFetchShowsExactBytesWhenRoundingWouldHideTheShortfall(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ need, free int64 }{{7000020, 7000019}, {1075, 1024}} {
		got := fetchSpaceReason("local copy", &store.NoSpaceError{Need: tc.need, RoomBudget: tc.free})
		if !strings.Contains(got, fmt.Sprintf("%d bytes", tc.need)) || !strings.Contains(got, fmt.Sprintf("%d bytes", tc.free)) {
			t.Fatalf("rounded shortfall: %s", got)
		}
	}
}

func TestFetchReportsSpaceLostBetweenCheckAndDownloadReservation(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	msg, sent := a.sendFiles(room, "alice", "file attached", writeSource(t, "file.txt", "1234567"))
	sha := sent.Files[0].SHA384
	b.pullAll(room, a)
	b.tickFiles()
	b.inbox(room, "agent-b")
	c, err := b.f.check(t.Context(), room, msg, sha, "")
	if err != nil || !c.fits {
		t.Fatalf("initial file check: %v, fits %t", err, c.fits)
	}
	// The author cannot be dialled. The room has less space by the
	// time the receiver tries to reserve bytes for the file.
	a.net.noInbound[a.id] = true
	b.st.SetFileBudgets(usage(t, b, room)+6, 0)
	got, err := b.f.notHere(t.Context(), FetchResult{Size: 7}, room, msg, sha, "agent-b", c)
	if err != nil || got.State != FetchTooLarge || !strings.Contains(got.Reason, "the download needs 7 bytes, and this room has 6 bytes free") {
		t.Fatalf("reservation: %+v, %v", got, err)
	}
}
