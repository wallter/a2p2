package web

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

type toNote struct {
	Note   string `json:"note"`
	Button string `json:"button"`
	Label  string `json:"label"`
	To     string `json:"to"`
	Room   string `json:"room,omitempty"`
}

func TestRoomActivityAndHumanAttention(t *testing.T) {
	t.Parallel()
	st, err := store.OpenTest(filepath.Join(t.TempDir(), "sidebar.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e := surfaceEnv(t, st, 1, nil)
	agent := e.agent(t, "worker")
	for _, text := range []string{"ordinary", "contact@human.com", "@human-helper", "@human.foo", "Review, @human?", "Check @human."} {
		if _, err := e.s.Send(e.ctx, node.SendInput{Agent: agent, Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	for _, in := range []node.SendInput{
		{Agent: agent, Text: "Please check @human", To: []string{e.s.HumanID()}},
		{Agent: agent, Text: "Proceed?", Choices: []string{"Yes", "No"}},
	} {
		if _, err := e.s.Send(e.ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	inbox, err := e.s.PageInbox(e.ctx, "")
	if err != nil || len(inbox.Questions) != 2 || inbox.Mentions[e.s.LocalRoom()] != 2 {
		t.Fatalf("human attention: %v, %d direct or choice, mentions %v", err, len(inbox.Questions), inbox.Mentions)
	}
	sv := server{s: e.s, ss: e.ss}
	result, err := sv.state(httptest.NewRequest("GET", "/api/state", nil))
	if err != nil {
		t.Fatal(err)
	}
	state := result.(map[string]any)
	id := e.s.LocalRoom()
	if state["room_activity"].(map[string]int64)[id] == 0 || state["human_mentions"].(map[string]int)[id] != 2 {
		t.Fatalf("activity %v mentions %v", state["room_activity"], state["human_mentions"])
	}
	cmd := exec.Command(needNode(t), "testdata/page_harness.js", "static/index.html", "static/app.js", "", "", "sidebar")
	if out, err := cmd.CombinedOutput(); err != nil || string(out) != "ok" {
		t.Fatalf("sidebar: %v %s", err, out)
	}
}

func TestReadToolsPanelCloses(t *testing.T) {
	t.Parallel()
	cmd := exec.Command(needNode(t), "testdata/page_harness.js", "static/index.html", "static/app.js", "", "", "readtools")
	if out, err := cmd.CombinedOutput(); err != nil || string(out) != "ok" {
		t.Fatalf("read tools: %v %s", err, out)
	}
}

func TestUpdatesSidebarToggle(t *testing.T) {
	t.Parallel()
	cmd := exec.Command(needNode(t), "testdata/page_harness.js", "static/index.html", "static/app.js", "", "", "updates")
	if out, err := cmd.CombinedOutput(); err != nil || string(out) != "ok" {
		t.Fatalf("updates toggle: %v\n%s", err, out)
	}
}

func TestUpdatesSidebarDefaultVisibility(t *testing.T) {
	t.Parallel()
	cmd := exec.Command(needNode(t), "testdata/page_harness.js", "static/index.html", "static/app.js", "", "", "updates-default")
	if out, err := cmd.CombinedOutput(); err != nil || string(out) != "ok" {
		t.Fatalf("updates default: %v\n%s", err, out)
	}
}

func TestRequestCardAgeAdvancesOnRefresh(t *testing.T) {
	t.Parallel()
	cmd := exec.Command(needNode(t), "testdata/page_harness.js", "static/index.html", "static/app.js", "", "", "request-age")
	if out, err := cmd.CombinedOutput(); err != nil || string(out) != "ok" {
		t.Fatalf("request age refresh: %v\n%s", err, out)
	}
}

func TestPageScriptDrawsTheSidebarInNode(t *testing.T) {
	t.Parallel()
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

	ids := []string{}
	for i := 0; i < 2; i++ {
		// Two rooms of one name, as after a join; the surface makes only one.
		id, err := e.rooms.CreateRoom(e.ctx, "team")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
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
	if !strings.Contains(got.Node, "alice") || !strings.Contains(got.Node, "level addressed in every room") {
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

	if len(sc.DoublePosts) != 1 || sc.DoubleLeft != "" {
		t.Errorf("two quick submits: posts %v, text left %q; want one post and an empty box", sc.DoublePosts, sc.DoubleLeft)
	}
	if len(sc.DraftPosts) != 1 || sc.DraftLeft != "typed while pending" {
		t.Errorf("typing during a send: posts %v, text left %q; want one post and the typed text kept", sc.DraftPosts, sc.DraftLeft)
	}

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

func TestComposerMentions(t *testing.T) {
	t.Parallel()
	st, err := store.OpenTest(filepath.Join(t.TempDir(), "mentions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e := surfaceEnv(t, st, 1, nil)
	alice := e.agent(t, "alice")
	bob := e.agent(t, "bob")
	zed := e.agent(t, "zed")
	for _, agent := range []string{alice, bob, zed} {
		if _, err := e.s.Levels(e.ctx, agent, "local", store.LevelAddressed); err != nil {
			t.Fatal(err)
		}
	}
	parent, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Text: "Hello"})
	if err != nil {
		t.Fatal(err)
	}
	sv := server{s: e.s, ss: e.ss}
	state, err := sv.state(httptest.NewRequest("GET", "/api/state", nil))
	if err != nil {
		t.Fatal(err)
	}
	writers, err := sv.writers(httptest.NewRequest("GET", "/api/writers?room="+e.s.LocalRoom(), nil))
	if err != nil {
		t.Fatal(err)
	}
	input, err := json.Marshal(map[string]any{"state": state, "writers": writers, "parent": parent.ID})
	if err != nil {
		t.Fatal(err)
	}
	bin, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("A2P2_REQUIRE_NODE") != "" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	cmd := exec.Command(bin, "testdata/page_harness.js", "static/index.html", "static/app.js", "", "", "mentions")
	cmd.Stdin = strings.NewReader(string(input))
	out, err := cmd.CombinedOutput()
	var posts []json.RawMessage
	if err != nil || json.Unmarshal(out, &posts) != nil || len(posts) != 4 {
		t.Fatalf("composer: %v %s", err, out)
	}
	for _, post := range posts {
		if _, err := sv.send(httptest.NewRequest("POST", "/api/send", strings.NewReader(string(post)))); err != nil {
			t.Fatalf("send %s: %v", post, err)
		}
	}
	for agent, want := range map[string]int{alice: 4, bob: 3, zed: 1} {
		in, err := e.s.Inbox(e.ctx, agent, "", node.InboxOpts{})
		if err != nil || len(in.Entries) != want {
			t.Fatalf("inbox %s: %v %+v", agent, err, in)
		}
	}
}

func TestPageScriptActiveAgentsForMeAndLongMessages(t *testing.T) {
	t.Parallel()
	page := exec.Command(needNode(t), "testdata/page_harness.js", "static/index.html", "static/app.js", "", "", "feedback")
	out, err := page.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("page controls: %v\n%s", err, out)
	}
}

func TestPageScriptHistoryVersionAndReceipts(t *testing.T) {
	t.Parallel()
	now := time.Now().Truncate(time.Millisecond)
	e, alice := fileSurface(t, node.MachineOpts{Now: func() time.Time { return now }})
	st, room := e.st, e.s.LocalRoom()
	handler := Handler(e.s, e.ss)
	get := func(path string, out any) {
		t.Helper()
		r := httptest.NewRequest("GET", "http://localhost/api/"+path+"?room="+room, nil)
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), out) != nil {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	version := func() string {
		var state pageState
		get("state", &state)
		return state.HistoryVersion
	}
	last := version()
	if last == "" {
		t.Fatal("missing history version")
	}
	refresh := func(want string) {
		t.Helper()
		next := version()
		if next == last {
			t.Fatalf("unchanged history version %q after %q", last, want)
		}
		last = next
		var history struct{ Entries []struct{ Text string } }
		get("history", &history)
		if want == "" && len(history.Entries) != 0 || want != "" && (len(history.Entries) != 1 || history.Entries[0].Text != want) {
			t.Fatalf("history after %q: %+v", want, history)
		}
		writes := st.Changes()
		for range 3 {
			if version() != last || st.Changes() != writes {
				t.Fatal("idle poll invalidated history or wrote to the store")
			}
		}
	}
	m, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Text: "first", To: []string{e.s.HumanID()}})
	if err != nil {
		t.Fatal(err)
	}
	refresh("first")
	if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Replaces: m.ID, Text: "edited"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Ack(e.ctx, e.s.HumanID(), m.ID, ""); err == nil || err.Error() != node.ErrAckTextChanged.Error() {
		t.Fatalf("ack before showing the edit: %v", err)
	}
	refresh("edited")
	if _, err := e.s.Ack(e.ctx, e.s.HumanID(), m.ID, ""); err != nil {
		t.Fatal(err)
	}
	last = version()
	if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Replaces: m.ID}); err != nil {
		t.Fatal(err)
	}
	refresh("")

	path := filepath.Join(t.TempDir(), "sample.txt")
	if err := os.WriteFile(path, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.AskBeforeFiles(e.ctx, room, false); err != nil {
		t.Fatal(err)
	}
	last = version()
	file, err := e.s.SendFiles(e.ctx, node.SendInput{Agent: alice, Room: room, Text: "attachment"}, []string{path})
	if err != nil || file.Message == "" {
		t.Fatalf("send file: %+v %v", file, err)
	}
	refresh("attachment")
	if err := st.NoteFileObs(e.ctx, room, file.Message, shaOf("data"), strings.Repeat("ab", 32), store.AnswerNotYet, now); err != nil {
		t.Fatal(err)
	}
	refresh("attachment")
	if res, err := e.s.Fetch(e.ctx, e.s.HumanID(), room, shaOf("data"), file.Message, 0); err != nil || res.State != node.FetchHere {
		t.Fatalf("fetch after history: %+v %v", res, err)
	}
	last = version()
	writes := st.Changes()
	now = now.Add(store.Retention)
	refresh("")
	if st.Changes() != writes {
		t.Fatal("expiry test unexpectedly wrote to the store")
	}
}

func TestPageScriptSkipsIdleHistory(t *testing.T) {
	t.Parallel()
	page := exec.Command(needNode(t), "testdata/page_harness.js", "static/index.html", "static/app.js", "", "", "history")
	out, err := page.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("history polling: %v\n%s", err, out)
	}
}
