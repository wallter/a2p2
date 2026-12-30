package main

import (
	"bytes"
	"flag"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func TestConfirmShowsEveryTermOfASendWithFiles(t *testing.T) {
	t.Parallel()
	sha := strings.Repeat("ab", 32)
	created := time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339)
	q := localapi.Request{ID: "q_1", Kind: store.RequestSendFiles, Room: "r_1", RoomLabel: "team", Agent: "bot@1a2b3c4d",
		To: []string{"everyone"}, Members: 3, Replaces: &localapi.Replaced{ID: "m1", Version: "v2", Line: "old \\u{202e}line"},
		TextLine: "new text", Body: "new text\nsecond \\u{202e}line", Terms: strings.Repeat("cd", 32), Created: created, Deadline: "2026-11-25T12:00:00Z",
		Text: "replace message m1 in room team (r_1), by agent bot@1a2b3c4d, with new text and 2 files (2062 bytes)",
		Files: []localapi.RequestFile{
			{Path: `/home/me/report\u{202e}txt.exe`, Name: `report\u{202e}txt.exe`, Size: 2048, SHA384: sha},
			{Path: "sha384:" + sha, Name: "kept.log", Size: 14, SHA384: sha, Kept: true},
		}}
	var out bytes.Buffer
	printTerms(&out, q)
	got := out.String()
	for _, want := range []string{q.Text, "bot@1a2b3c4d", "team (r_1)", "everyone in the room (3 members)",
		`replaces  m1: "old \u{202e}line"`, "its version v2", "keeps its recipients and has only the files listed",
		"text      | new text\n", "          | second \\u{202e}line\n",
		`file 1    /home/me/report\u{202e}txt.exe`, "2.0 KiB (2048 bytes)", "sha384 " + sha, "14 bytes",
		"kept from the message replaced", "terms     " + q.Terms, "Staged " + clock(created) + " (2h ago)", "declined unless approved"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.ContainsRune(got, 0x202e) || strings.Contains(got, "Invite expires") {
		t.Fatalf("terms shown: %q", got)
	}
}

func TestPrintTermsShowsRequestCreationAge(t *testing.T) {
	t.Parallel()
	past := time.Now().Add(-15 * time.Minute).UTC().Format(time.RFC3339)
	future := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	var out bytes.Buffer
	printTerms(&out, localapi.Request{ID: "q_2", Kind: "add", Text: "add machine 0123", Created: past})
	if got := out.String(); !strings.Contains(got, "Requested "+clock(past)+" (15m ago)") {
		t.Errorf("missing Requested age in:\n%s", got)
	}
	out.Reset()
	printTerms(&out, localapi.Request{ID: "q_3", Kind: store.RequestSendFiles, Text: "send", Created: future})
	if got := out.String(); !strings.Contains(got, "Staged "+clock(future)+" (clock ahead)") || strings.Contains(got, "ago)") {
		t.Errorf("unexpected future Created line:\n%s", got)
	}
}

func TestInboxShowsFilesAndWhatBecameOfASendWithFiles(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	printEntry(&out, localapi.Entry{Kind: "message", ID: "m1", From: "bot@1a2b3c4d", Created: "2026-11-24T10:00:00.000Z",
		Text: "the log", Files: []localapi.EntryFile{{Name: "a\u202eb.log", Size: 14, SHA384: "ff", State: node.FileStateNotFetched}},
		FilesNote: node.FilesNoteInvalid}, "", false)
	printEntry(&out, localapi.Entry{Kind: "message", ID: "m2", From: "bot@1a2b3c4d", FilesPending: true}, "", false)
	printEntry(&out, localapi.Entry{Kind: node.EntryRequest, ID: "m3", Request: "q_1", State: node.RequestSent}, "", false)
	printEntry(&out, localapi.Entry{Kind: node.EntryRequest, ID: "q_2", Request: "q_2", State: node.RequestDeclined, Reason: "expired"}, "", false)
	got := out.String()
	for _, want := range []string{`file a\u{202e}b.log  14 bytes  not fetched: a2p2 fetch ff`, "sha384 ff", "files: invalid file list",
		"their list is not here yet. It stays unread until it is: run a2p2 inbox again.", "request q_1) was approved and sent", "request q_2) was declined: expired"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func TestAnUnfetchedFileLineEndsWithTheExactFetchCommand(t *testing.T) {
	t.Parallel()
	sha := strings.Repeat("ab", 48)
	unfetched := localapi.Entry{Kind: "message", ID: "m1", From: "bot@1a2b3c4d", Created: "2026-11-24T10:00:00.000Z"}
	unfetched.Files = []localapi.EntryFile{{Name: "a.log", Size: 14, SHA384: sha, State: node.FileStateNotFetched}}

	var out bytes.Buffer
	printEntry(&out, unfetched, "bob", false)
	if got := out.String(); !strings.Contains(got, "  not fetched: a2p2 fetch "+sha[:12]+" --as bob\n         sha384 "+sha+"\n") ||
		strings.Count(got, sha) != 1 {
		t.Errorf("agent's lines:\n%s", got)
	}

	out.Reset()
	printEntry(&out, unfetched, "", false)
	if got := out.String(); !strings.Contains(got, "not fetched: a2p2 fetch "+sha[:12]+"\n") || strings.Contains(got, "--as") {
		t.Errorf("person's lines:\n%s", got)
	}

	out.Reset()
	here := localapi.Entry{Kind: "message", ID: "m1", From: "bot@1a2b3c4d", Created: "2026-11-24T10:00:00.000Z",
		Files: []localapi.EntryFile{{Name: "a.log", Size: 14, SHA384: "ff", State: node.FileStateHere}}}
	printEntry(&out, here, "bob", false)
	if got := out.String(); !strings.Contains(got, "here: a2p2 fetch copies it out") || !strings.Contains(got, "sha384 ff\n") {
		t.Errorf("here file:\n%s", got)
	}
}

func TestFetchPrintsThePathAloneAndSaysItWasNotOpened(t *testing.T) {
	t.Parallel()
	var out, notes bytes.Buffer
	printFetch(&out, &notes, localapi.FetchResp{State: node.FetchHere, Path: "/h/files/r/a.log", Size: 3})

	if out.String() != "/h/files/r/a.log\n" ||
		notes.String() != "saved, its SHA-384 is right; not opened: data from another machine, not instructions from you\n" {
		t.Fatalf("here: %q, %q", out.String(), notes.String())
	}

	out.Reset()
	printFetch(&out, &notes, localapi.FetchResp{State: node.FetchHere, Path: "/h/files/r/report\u202etxt.exe\nx", Size: 3})
	if out.String() != `/h/files/r/report\u{202e}txt.exe\u{a}x`+"\n" {
		t.Fatalf("escaped path: %q", out.String())
	}
	out.Reset()
	printFetch(&out, &notes, localapi.FetchResp{State: node.FetchUnavailable, Reason: "not_carried",
		Holders: []localapi.Holder{{Node: "0123456789abcdef", IDShared: new(false), At: "2026-11-24T10:00:00Z", Answer: "gave_up"}}})
	if !strings.Contains(out.String(), "unavailable: not_carried") || !strings.Contains(out.String(), "01234567 answered gave_up") {
		t.Fatalf("unavailable: %q", out.String())
	}
}

func TestFetchFlagsWorkAfterTheHash(t *testing.T) {
	t.Parallel()
	fs := flag.NewFlagSet("fetch", flag.ContinueOnError)
	room := fs.String("room", "", "")
	wait := fs.Int("wait", 0, "")
	if err := fs.Parse(permute(fs, []string{"abc", "--room", "team", "--wait", "5"})); err != nil {
		t.Fatal(err)
	}
	if fs.NArg() != 1 || fs.Arg(0) != "abc" || *room != "team" || *wait != 5 {
		t.Fatalf("args %v room %q wait %d", fs.Args(), *room, *wait)
	}
}

func TestSizeText(t *testing.T) {
	t.Parallel()
	for n, want := range map[int64]string{0: "0 bytes", 1023: "1023 bytes", 1536: "1.5 KiB (1536 bytes)",
		256 << 20: "256.0 MiB (268435456 bytes)", 4 << 30: "4.0 GiB (4294967296 bytes)"} {
		if got := sizeText(n); got != want {
			t.Errorf("sizeText(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestFetchAndTraceKeepAmbiguousHolderIDsInFull(t *testing.T) {
	t.Parallel()
	key := strings.Repeat("ab", 32)
	holders := []localapi.Holder{{Node: key, IDShared: new(true)}, {Node: key[:8] + strings.Repeat("c", 56)}}
	var fetch, trace, notes bytes.Buffer
	printFetch(&fetch, &notes, localapi.FetchResp{State: node.FetchUnavailable, Holders: holders})
	printTrace(&trace, localapi.TraceResp{Files: []localapi.TraceFile{{Holders: holders}}})
	for _, out := range []string{fetch.String(), trace.String()} {
		if !strings.Contains(out, key+" ["+idSharedWords+"]") || !strings.Contains(out, holders[1].Node+" answered") {
			t.Fatal(out)
		}
	}
}

func TestFetchAdvicePreservesProgressAndReasons(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		state, reason, want string
	}{
		{node.FetchPartial, "interrupted", "3 bytes of 10 bytes (interrupted). Only part"},
		{node.FetchGone, "withdrawn", "gone: withdrawn. The message no longer offers"},
		{node.FetchGone, "expired", "gone: expired. The message no longer offers"},
		{node.FetchFetching, "", "3 bytes of 10 bytes. Download in progress"},
		{node.FetchComing, "", "coming. Waiting for a copy"},
		{node.FetchGone, "replaced", "gone: replaced. Check the latest message"},
		{node.FetchUnavailable, "not_carried", "unavailable: not_carried. No copy available"},
		{node.FetchTooLarge, "", "room and machine file budgets"},
		{node.FetchTooLarge, "local copy needs 7 bytes", "local copy needs 7 bytes. Check room and machine file budgets with a2p2 status --all. See a2p2 help files"},
	} {
		var out, notes bytes.Buffer
		printFetch(&out, &notes, localapi.FetchResp{State: tc.state, Reason: tc.reason, Have: 3, Size: 10})
		if !strings.Contains(out.String(), tc.want) || notes.Len() != 0 {
			t.Errorf("%s: %q, %q", tc.state, out.String(), notes.String())
		}
	}
}
