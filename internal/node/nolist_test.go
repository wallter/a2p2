package node

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func (e *listScene) seenOf(x Entry) SeenResult {
	e.t.Helper()
	res, err := e.s.Seen(context.Background(), e.agent, []store.Read{{Key: x.Key, Version: x.Version}})
	if err != nil || len(res) != 1 {
		e.t.Fatal(res, err)
	}
	return res[0]
}

func TestAMessageReadBeforeItsFileListStaysUnreadUntilTheListIsThere(t *testing.T) {
	inListScene(t, !listGone, func(e *listScene) {
		id := e.file("with a file")
		early := e.read(InboxOpts{}).v.Entries
		if len(early) != 1 || !early[0].FilesPending {
			t.Fatalf("not read without its list: %+v", early)
		}
		if _, err := e.s.Thread(context.Background(), e.agent, id, ""); err != nil {
			t.Fatal(err)
		}
		if x := e.seenOf(early[0]); x.Confirmed || x.Reason != SeenCut {
			t.Fatalf("confirmed without the list: %+v", x)
		}
		e.open()
		synctest.Wait()
		late := e.read(InboxOpts{}).v.Entries
		if len(late) != 1 || late[0].ID != id || len(late[0].Files) != 1 {
			t.Fatalf("the files were never told: %+v", late)
		}
		if x := e.seenOf(late[0]); !x.Confirmed {
			t.Fatalf("not confirmed with its list: %+v", x)
		}
	})
}

func TestAThreadViewOrACutPageWithoutTheFileListReadsNothing(t *testing.T) {
	inListScene(t, !listGone, func(e *listScene) {
		ctx := context.Background()
		id := e.file("@everyone with a file " + strings.Repeat("long ", 1500))
		if _, err := e.s.Thread(ctx, e.agent, id, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := e.s.Ack(ctx, e.agent, id, ""); err == nil {
			t.Fatal("handled a message whose list it never had")
		}
		page := e.read(InboxOpts{MaxBytes: 4000, Ceiling: 4000, Size: func(v InboxView) (n int) {
			for _, x := range v.Entries {
				n += 200 + len(x.Text)
			}
			return n
		}}).v.Entries
		if len(page) != 1 || page[0].TextCut == 0 || !page[0].FilesPending {
			t.Fatalf("not cut and without its list: %+v", page)
		}
		reads := []store.Read{{Key: page[0].Key, Version: page[0].Version}}
		if res, err := e.s.SeenCut(ctx, e.agent, reads); err != nil || res[0].Confirmed {
			t.Fatalf("a cut start stood for the list too: %+v %v", res, err)
		}
		e.open()
		synctest.Wait()
		late := e.read(InboxOpts{}).v.Entries
		if len(late) != 1 || len(late[0].Files) != 1 {
			t.Fatalf("the files were never told: %+v", late)
		}
		if x := e.seenOf(late[0]); !x.Confirmed {
			t.Fatalf("an old mark still keeps it unread: %+v", x)
		}
	})
}

func TestAMessageWhoseFileListIsGivenUpIsReadAsAnyOther(t *testing.T) {
	inListScene(t, listGone, func(e *listScene) {
		e.file("with a file")
		early := e.read(InboxOpts{}).v.Entries
		for range core.ListTries {
			if err := e.b.st.ListFailed(context.Background(), e.room, early[0].Version, time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		late := e.read(InboxOpts{}).v.Entries
		if len(late) != 1 || late[0].FilesPending || late[0].FilesNote != FilesNoteUnavailable {
			t.Fatalf("still pending: %+v", late)
		}
		if x := e.seenOf(late[0]); !x.Confirmed {
			t.Fatalf("not confirmed: %+v", x)
		}
	})
}

func TestAWaitTellsOfAMessageAgainWhenItsFileListArrives(t *testing.T) {
	inListScene(t, !listGone, func(e *listScene) {
		id := e.file("with a file")
		wait := func() WaitView {
			v, err := e.s.WaitMail(context.Background(), e.agent, "", WaitOpts{InboxOpts: InboxOpts{Wait: 10 * time.Second}, Confirm: true})
			if err != nil {
				t.Fatal(err)
			}
			var reads []store.Read
			for _, x := range v.Entries {
				reads = append(reads, store.Read{Key: x.Key, Version: x.Version})
			}
			if err := e.s.Reported(context.Background(), e.agent, "", reads, false); err != nil {
				t.Fatal(err)
			}
			return v
		}
		if v := wait(); len(v.Entries) != 1 || !v.Entries[0].FilesPending {
			t.Fatalf("not reported without its list: %+v", v.Entries)
		}
		if v := wait(); len(v.Entries) != 0 {
			t.Fatalf("reported again with nothing new: %+v", v.Entries)
		}
		e.open()
		synctest.Wait()
		if v := wait(); len(v.Entries) != 1 || v.Entries[0].ID != id || len(v.Entries[0].Files) != 1 {
			t.Fatalf("the files were never told: %+v", v.Entries)
		}
		if v := wait(); len(v.Entries) != 0 || v.Unread != 0 {
			t.Fatalf("still unread after the next wait: %+v", v)
		}
	})
}
