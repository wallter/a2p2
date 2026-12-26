//go:build unix

package sessions

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/prompts"
)

func codexPatch(method, item, diff string) string {
	change := fmt.Sprintf(`[{"path":"/w/a","diff":%q,"kind":{"type":"add"}}]`, diff)
	if method == "item/started" {
		return fmt.Sprintf(`{"method":"item/started","params":{"threadId":"t1","turnId":"u","item":{"id":%q,"type":"fileChange","changes":%s}}}`, item, change)
	}
	return fmt.Sprintf(`{"method":"item/fileChange/patchUpdated","params":{"threadId":"t1","turnId":"u","itemId":%q,"changes":%s}}`, item, change)
}

// An approval that a person read is not an approval of the patch that Codex
// shows a moment later.
func TestCodexPatchThatChangesWhileItsPromptIsOpenNeedsANewLookAndCanOnlyBeDenied(t *testing.T) {
	t.Parallel()
	f := &fakeCodex{t: t, thread: codexWaits, pending: []string{
		codexPatch("item/started", "f1", "one\n"),
		codexAsks(0, "f1", "fileChange", ""),
	}}
	f.decided = func(int, string) { f.say(codexResolved(0), codexWorks, codexEnded("f1", "declined")) }
	src := &codexPrompts{codex: codexServer(t, f.serve), settle: 100 * time.Millisecond, stay: 150 * time.Millisecond}
	board := prompts.NewBoard(func() bool { return true }, src)
	ctx, cancel := context.WithCancel(t.Context())
	ran := make(chan struct{})
	go func() { defer close(ran); board.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-ran })
	card := func(holds string) prompts.Card {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			cards, _ := board.Open()
			if len(cards) == 1 && strings.Contains(cards[0].Text, holds) {
				return cards[0]
			}
			if time.Now().After(deadline) {
				t.Fatalf("no card with %q: %+v", holds, cards)
			}
		}
	}

	first := card("one")
	if !first.Whole {
		t.Fatalf("the patch as first asked: %+v", first)
	}
	f.say(codexPatch("item/fileChange/patchUpdated", "f1", "two\n"))
	second := card("two")
	if second.ID != first.ID || second.Hash == first.Hash || second.Whole || strings.Contains(second.Text, "one") {
		t.Errorf("the changed card: %+v, was %+v", second, first)
	}
	if _, _, err := board.Answer(ctx, first.ID, first.Hash, prompts.Once); !errors.Is(err, prompts.ErrChanged) {
		t.Errorf("an answer to the text before: %v", err)
	}
	if _, _, err := board.Answer(ctx, second.ID, second.Hash, prompts.Once); !errors.Is(err, prompts.ErrNotWhole) {
		t.Errorf("allowing a patch that was not asked about: %v", err)
	}
	if slices.Contains(f.called(), "accept") {
		t.Fatalf("Codex was told to accept: %v", f.called())
	}
	if _, as, err := board.Answer(ctx, second.ID, second.Hash, prompts.Deny); as != prompts.Done || err != nil {
		t.Errorf("denying it: %q %v", as, err)
	}
}
