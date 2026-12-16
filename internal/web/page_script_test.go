package web

import (
	"encoding/json"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// toNote is what the line below the message box (#to-note) and the Send
// button said; Room names the room the harness switched to (roomChange), and
// To the value of the "To" select at the capture.
type toNote struct {
	Note   string `json:"note"`
	Button string `json:"button"`
	Label  string `json:"label"`
	To     string `json:"to"`
	Room   string `json:"room,omitempty"`
}

// TestPageScriptDrawsTheSidebarInNode runs static/app.js, unchanged, in Node
// against the real handler, with a small stand-in for the DOM
// (testdata/page_harness.js), and requires that the first refresh finishes
// without an error and that the sidebar lists every room. A second part
// drives a recipient chosen from the author list across a poll that no
// longer holds that author's messages, and checks the line below the message
// box and the Send button: who is told with nobody chosen, with one agent
// chosen, again after going back to everyone, after a room change (the
// choice does not carry over) and while a reply is written.
//
// It needs node on PATH. Without it the test is skipped, unless
// A2P2_REQUIRE_NODE is set (make web-js sets it, and prints its own skip
// line when node is missing).
func TestPageScriptDrawsTheSidebarInNode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("not run on Windows: the harness has not been tried there (node paths and the Windows job are untested)")
	}
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("A2P2_REQUIRE_NODE") != "" {
			t.Fatal("A2P2_REQUIRE_NODE is set and node is not on PATH")
		}
		t.Skip("node is not on PATH: the page script was not run (make web-js reports this too)")
	}
	e := setup(t)
	alice := e.agent(t, "alice")
	// Two rooms with one label: the sidebar must tell them apart.
	ids := []string{}
	for i := 0; i < 2; i++ {
		r, err := e.s.CreateRoom(e.ctx, "team")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
	}
	if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Room: ids[0], Text: "hello from alice"}); err != nil {
		t.Fatal(err)
	}

	if _, err := e.s.Levels(e.ctx, alice, "local", store.LevelAddressed); err != nil {
		t.Fatal(err)
	}
	allowed := e.allowSetup(t, ids[1])

	page := exec.Command(nodeBin, "testdata/page_harness.js", "static/index.html", "static/app.js", e.srv.URL, "c="+e.ss.Code(), ids[0])
	page.Env = append(os.Environ(), "SEE_PERMISSION=1", "SWITCH_ROOM=1")
	out, err := page.Output()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got struct {
		Errors           []string `json:"errors"`
		AppHiddenBefore  bool     `json:"appHiddenBefore"`
		AppHidden        bool     `json:"appHidden"`
		ConnectionHidden bool     `json:"connectionHidden"`
		Connection       string   `json:"connection"`
		RoomIDs          []string `json:"roomIds"`
		Rooms            []string `json:"rooms"`
		Roomhead         string   `json:"roomhead"`
		Permissions      string   `json:"permissions"`
		PermissionsSeen  *string  `json:"permissionsSeen"`
		Stream           string   `json:"stream"`
		Node             string   `json:"node"`
		ToOptions        []string `json:"toOptions"`
		Scenario         struct {
			Author       string  `json:"author"`
			NextText     string  `json:"nextText"`
			SearchResult string  `json:"searchResult"`
			SearchClosed bool    `json:"searchClosed"`
			OtherDraft   *string `json:"otherDraft"`
			Restored     struct {
				Draft string `json:"draft"`
				To    string `json:"to"`
			} `json:"restored"`
			ToAfterReload     string           `json:"toAfterReload"`
			Posts             []map[string]any `json:"posts"`
			RefusedPosts      []map[string]any `json:"refusedPosts"`
			RefusedErr        string           `json:"refusedErr"`
			DoublePosts       []map[string]any `json:"doublePosts"`
			DoubleLeft        string           `json:"doubleLeft"`
			DraftPosts        []map[string]any `json:"draftPosts"`
			DraftLeft         string           `json:"draftLeft"`
			EveryoneNote      toNote           `json:"everyoneNote"`
			ReplyNote         toNote           `json:"replyNote"`
			AgentNote         toNote           `json:"agentNote"`
			EveryoneAgainNote toNote           `json:"everyoneAgainNote"`
			RoomChange        toNote           `json:"roomChange"`
			AfterReplyNote    toNote           `json:"afterReplyNote"`
		} `json:"scenario"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("harness output %q: %v", out, err)
	}
	if len(got.Errors) > 0 {
		t.Errorf("errors: %v", got.Errors)
	}
	if !got.AppHiddenBefore || got.AppHidden {
		t.Errorf("the app must start hidden (index.html) and be shown by the script: before=%v after=%v", got.AppHiddenBefore, got.AppHidden)
	}
	if !got.ConnectionHidden {
		t.Errorf("the page shows its status line: %q", got.Connection)
	}
	st := e.state(t)
	want := []string{}
	for _, r := range st.Status.Rooms {
		want = append(want, r.ID)
	}
	have := append([]string(nil), got.RoomIDs...)
	sort.Strings(want)
	sort.Strings(have)
	if strings.Join(have, ",") != strings.Join(want, ",") || len(want) < 3 {
		t.Fatalf("sidebar room ids %q, the server has %q", have, want)
	}
	same := 0
	for i, r := range got.Rooms {
		if strings.HasPrefix(r, "team (") && strings.Contains(r, got.RoomIDs[i]) {
			same++
		}
	}
	if same != 2 {
		t.Errorf("rooms with one label should show their ids: %q", got.Rooms)
	}
	if !strings.Contains(got.Node, "alice") || !strings.Contains(got.Node, "level local: addressed; other rooms: all") {
		t.Errorf("the agent list is missing alice: %q", got.Node)
	}
	if got.Roomhead != "team ("+ids[0]+")" {
		t.Errorf("room heading %q", got.Roomhead)
	}
	if !strings.Contains(got.Permissions, "open until") || !strings.Contains(got.Permissions, allowed.Machines[0]) || !strings.Contains(got.Permissions, "I have seen this") {
		t.Errorf("the setup permission is not shown: %q", got.Permissions)
	}
	if got.PermissionsSeen == nil || *got.PermissionsSeen != "" {
		t.Error("the open permission stayed on the page after it was seen")
	}
	if !strings.Contains(got.Stream, "hello from alice") {
		t.Errorf("the stream does not show alice's message: %q", got.Stream)
	}

	// A recipient chosen before a poll that no longer holds their messages
	// stays the recipient: the message is not sent to the whole room.
	sc := got.Scenario
	if sc.Author != "alice@"+st.Status.Node {
		t.Fatalf("the recipient list has no author to choose: %q", got.ToOptions)
	}
	if sc.ToAfterReload != sc.Author {
		t.Errorf("after a reload without %q the recipient is %q", sc.Author, sc.ToAfterReload)
	}
	if len(sc.Posts) != 1 {
		t.Fatalf("posts after choosing a recipient: %v", sc.Posts)
	}
	if to, _ := sc.Posts[0]["to"].([]any); len(to) != 1 || to[0] != sc.Author {
		t.Errorf("the message was sent without its recipient: %v", sc.Posts[0])
	}
	if len(sc.RefusedPosts) != 0 || sc.RefusedErr == "" {
		t.Errorf("a draft whose recipient is lost must be refused with a reason: posts %v, error %q", sc.RefusedPosts, sc.RefusedErr)
	}
	// Two submits before the first request ends send once, and the box is
	// cleared; text typed while a send is pending is not erased.
	if len(sc.DoublePosts) != 1 || sc.DoubleLeft != "" {
		t.Errorf("two quick submits: posts %v, text left %q; want one post and an empty box", sc.DoublePosts, sc.DoubleLeft)
	}
	if len(sc.DraftPosts) != 1 || sc.DraftLeft != "typed while pending" {
		t.Errorf("typing during a send: posts %v, text left %q; want one post and the typed text kept", sc.DraftPosts, sc.DraftLeft)
	}

	// The line below the message box and the Send button say who is told,
	// and follow the choice, the room and the reply.
	const everyoneRest = ". Start with @everyone to include agents set to Addressed."
	team0 := "Posting in team (" + ids[0] + ")" + everyoneRest
	if sc.EveryoneNote.Note != team0 || sc.EveryoneNote.Button != "Post to room" || sc.EveryoneNote.Label != "" {
		t.Errorf("room post: %+v, want note %q and Post to room with no label override", sc.EveryoneNote, team0)
	}
	if sc.ReplyNote.To != "" ||
		sc.ReplyNote.Note != "Addressed to "+alice+". Everyone in the room can read this." ||
		sc.ReplyNote.Button != "Reply" || sc.ReplyNote.Label != "Reply to "+alice {
		t.Errorf("while a reply is written: %+v; want the author of the message answered, whom the daemon tells for a reply without addressees", sc.ReplyNote)
	}
	if sc.AgentNote.Note != "Addressed to "+alice+". Everyone in the room can read this." ||
		sc.AgentNote.Button != "Send" || sc.AgentNote.Label != "Send to "+alice {
		t.Errorf("with one agent chosen: %+v", sc.AgentNote)
	}
	if sc.EveryoneAgainNote.Note != team0 || sc.EveryoneAgainNote.Button != "Post to room" || sc.EveryoneAgainNote.Label != "" {
		t.Errorf("after going back to everyone: %+v", sc.EveryoneAgainNote)
	}
	if sc.NextText != "next message" || sc.AfterReplyNote.To != "Whole room" || sc.AfterReplyNote.Note != team0 || sc.AfterReplyNote.Button != "Post to room" || sc.AfterReplyNote.Label != "" {
		t.Errorf("after a reply whose refresh stalls: %+v; the next message goes to the room", sc.AfterReplyNote)
	}
	if sc.SearchResult != "1 of 1" || !sc.SearchClosed {
		t.Errorf("search result %q, cleared on room change: %v", sc.SearchResult, sc.SearchClosed)
	}
	if sc.OtherDraft == nil || *sc.OtherDraft != "" || sc.Restored.Draft != "for alice only" || sc.Restored.To != sc.Author {
		t.Errorf("draft in other room %v, restored %+v, want original recipient %q", sc.OtherDraft, sc.Restored, sc.Author)
	}
	if sc.RoomChange.Room != ids[1] || sc.RoomChange.To != "" ||
		sc.RoomChange.Note != "Posting in team ("+ids[1]+")"+everyoneRest || sc.RoomChange.Button != "Post to room" || sc.RoomChange.Label != "" {
		t.Errorf("after changing the room: %+v; the choice must not carry over and the line must name the new room", sc.RoomChange)
	}
}
