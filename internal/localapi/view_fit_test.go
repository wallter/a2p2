package localapi

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
)

func viewPrefix(es []node.Entry, n int, forward bool) []node.Entry {
	if forward {
		return es[:n]
	}
	return es[len(es)-n:]
}

func viewFixture(n int, forward bool) []node.Entry {
	es := make([]node.Entry, n)
	for i := range es {
		room := "r"
		if !forward && i%3 == 1 {
			room = "s"
		}
		es[i] = node.Entry{ID: strings.Repeat("a", 64), Room: room, RoomLabel: room + "<&>", From: "worker@12345678", Parent: "parent", ParentLine: "preview <&>", Text: "Check the result.\nRun tests."}
	}
	return es
}

func TestViewFitMatchesRenderedBoundaries(t *testing.T) {
	t.Parallel()
	for _, kind := range []pageKind{threadPage, historyPage} {
		for _, count := range []int{0, 1, 2, 30} {
			es := viewFixture(count, kind == threadPage)
			for i := range es {
				if i%4 == 1 {
					es[i].ParentLine = "another preview\n<&>🙂"
				}
				if i%5 == 2 {
					es[i].RoomLabel = "longer name\u202e"
				}
				if i%7 == 4 {
					es[i].RoomLabel = ""
				}
				if i%6 == 3 {
					es[i].Files = []node.EntryFile{{Name: "quote\".txt", Size: 124}}
				}
			}
			if n, need := kind.fit(es, 32000, "r"); n != count || need != 0 {
				t.Fatalf("kind %d count %d: %d, %d", kind, count, n, need)
			}
			for n := 1; n <= count; n++ {
				page := kind.render(viewPrefix(es, n, kind == threadPage), "r", n < count)
				raw, err := ToolJSON(page)
				if err != nil {
					t.Fatal(err)
				}
				for _, budget := range []int{len(raw) - 1, len(raw), len(raw) + 1} {
					want, need := n, 0
					if budget < len(raw) {
						want--
						if want == 0 {
							need = len(raw)
						}
					}
					if got, required := kind.fit(es, budget, "r"); got != want || required != need {
						t.Fatalf("kind %d count %d budget %d: got (%d,%d) want (%d,%d)", kind, count, budget, got, required, want, need)
					}
				}
			}
		}
	}
}

func TestAThreadThatFitsWholeLeavesNothingOut(t *testing.T) {
	t.Parallel()
	es := viewFixture(3, true)
	es[1].Text = "ok"
	es[1].ParentLine = ""
	r := ViewReq{Thread: es[0].ID}
	budget := toolPageSize(renderView(es, "r", ""))
	shown, gap := ends(es, 1)
	if noted := toolPageSize(renderView(shown, "r", r.gapNote(gap))); noted <= budget {
		t.Fatalf("the fixture needs the note to cost more than the middle message: %d <= %d", noted, budget)
	}
	if tail, need := r.fitEnds(es, budget, "r"); tail != 2 || need > budget {
		t.Fatalf("tail %d, need %d, budget %d", tail, need, budget)
	}
}

func (kind pageKind) render(es []node.Entry, local string, partial bool) ToolInbox {
	if partial {
		return renderView(es, local, kind.note())
	}
	return renderView(es, local, "")
}

func (kind pageKind) fit(es []node.Entry, budget int, local string) (int, int) {
	return kind.fitNoted(es, budget, local, kind.note())
}
