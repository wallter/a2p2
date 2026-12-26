package mcpshim

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wallter/a2p2/internal/localapi"
)

func TestPeersAndWhoami(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a, b := connect(t, c, "alice"), connect(t, c, "bob")
	alice := agentID(t, a)
	agentID(t, b)
	ok(t, a, "send", map[string]any{"text": "hi"})
	var p struct {
		Machine string `json:"machine"`
		Name    string `json:"machine_name"`
		Rooms   []struct {
			Room     string `json:"room"`
			Label    string `json:"room_label"`
			Machines []struct {
				Machine string `json:"machine"`
				Name    string `json:"machine_name"`
				Admin   bool
			}
			Agents []struct {
				Agent    string `json:"agent"`
				LastSeen string `json:"last_seen"`
			} `json:"agents_seen_writing"`
		}
		LocalAgents []struct {
			Agent string `json:"agent"`
		} `json:"local_agents"`
	}
	s := ok(t, b, "peers", nil)
	if err := json.Unmarshal([]byte(s), &p); err != nil || len(p.Rooms) != 1 || p.Rooms[0].Label != "local" ||
		len(p.Rooms[0].Machines) != 1 || !p.Rooms[0].Machines[0].Admin || p.Rooms[0].Machines[0].Name != "testbox" ||
		len(p.LocalAgents) != 3 || p.LocalAgents[0].Agent == "" || len(p.Rooms[0].Agents) != 1 ||
		p.Rooms[0].Agents[0].Agent != alice || p.Rooms[0].Agents[0].LastSeen == "" || p.Name != "testbox" {
		t.Fatal(err, s)
	}
	var w map[string]any
	if err := json.Unmarshal([]byte(ok(t, a, "whoami", nil)), &w); err != nil || !strings.HasPrefix(w["agent"].(string), "alice@") ||
		!strings.HasPrefix(w["human"].(string), "human@") || w["machine"] != p.Machine || w["machine_name"] != "testbox" {
		t.Fatal(err, w)
	}
	rooms := w["rooms"].([]any)
	if r := rooms[0].(map[string]any); r["room"] != p.Rooms[0].Room || r["room_label"] != "local" {
		t.Fatal(w)
	}
}

func TestEveryToolResultIsAJSONObject(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a, b := connect(t, c, "alice"), connect(t, c, "bob")
	bob := agentID(t, b)
	id := idOf(t, ok(t, a, "send", map[string]any{"text": "q", "to": []string{bob}}))
	for _, x := range []struct {
		cs   *mcp.ClientSession
		tool string
		args map[string]any
	}{
		{a, "whoami", nil}, {a, "peers", nil}, {a, "inbox", nil}, {b, "inbox", map[string]any{"thread": id}},
		{b, "inbox", nil}, {b, "reply", map[string]any{"id": id, "text": "a"}},
		{a, "send", map[string]any{"text": "v2", "replaces": id}}, {a, "ask_human", map[string]any{"question": "?"}},
	} {
		out := ok(t, x.cs, x.tool, x.args)
		var m map[string]any
		if err := json.Unmarshal([]byte(out), &m); err != nil {
			t.Errorf("%s: %v: %s", x.tool, err, out)
		}
	}
	id2 := idOf(t, ok(t, a, "send", map[string]any{"text": "q2", "to": []string{bob}}))
	ok(t, b, "inbox", nil)
	if r := parse(t, ok(t, b, "ack", map[string]any{"id": id2})); r.Handled != id2 || r.Report == "" {
		t.Fatalf("ack = %+v", r)
	}
}

func TestInboxEntriesAreCompact(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a, b := connect(t, c, "alice"), connect(t, c, "bob")
	agentID(t, a)
	bob := agentID(t, b)
	id := idOf(t, ok(t, a, "send", map[string]any{"text": "hello1", "to": []string{bob}}))
	out := ok(t, b, "inbox", nil)
	var m struct {
		Messages []map[string]any `json:"messages"`
		Rooms    []map[string]any `json:"rooms"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil || len(m.Messages) != 1 || len(m.Rooms) != 1 {
		t.Fatal(err, out)
	}
	for _, k := range []string{"key", "version", "kind", "room", "from_node", "thread", "parent_state"} {
		if _, has := m.Messages[0][k]; has {
			t.Errorf("entry has %s: %s", k, out)
		}
	}
	if strings.Count(out, id) != 1 || strings.Contains(out, "\n ") || len(out) > 452 {
		t.Errorf("%d bytes: %s", len(out), out)
	}
	t.Logf("one entry: %d bytes", len(out))
	if !isEmpty(t, ok(t, b, "inbox", nil)) {
		t.Fatal("not confirmed seen")
	}
}

func TestInboxRecentShowsTheRoomsLastMessagesAndMarksNothing(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connect(t, c, "alice")
	agentID(t, a)
	for _, s := range []string{"one", "two", "three"} {
		ok(t, a, "send", map[string]any{"text": s})
	}
	b := connectAll(t, c, "late")
	agentID(t, b)
	if !isEmpty(t, ok(t, b, "inbox", nil)) {
		t.Fatal("U3: a newcomer's inbox starts empty")
	}
	r := parse(t, ok(t, b, "inbox", map[string]any{"recent": 2, "room": "local"}))
	if len(r.Messages) != 2 || r.Messages[0].Text != "two" || r.Messages[1].Text != "three" || r.MarkedSeen {
		t.Fatalf("recent = %+v", r)
	}
	ok(t, a, "send", map[string]any{"text": "four"})
	if es := parseEntries(t, ok(t, b, "inbox", map[string]any{"recent": 1})); len(es) != 1 || es[0].Text != "four" {
		t.Fatalf("recent default room = %+v", es)
	}
	if es := parseEntries(t, ok(t, b, "inbox", nil)); len(es) != 1 || es[0].Text != "four" {
		t.Fatalf("recent marked something seen: %+v", es)
	}

	for i := range maxRecent {
		ok(t, a, "send", map[string]any{"text": fmt.Sprintf("more %d", i)})
	}
	if es := parseEntries(t, ok(t, b, "inbox", map[string]any{"recent": maxRecent + 1})); len(es) != maxRecent || es[0].Text != "more 0" {
		t.Fatalf("recent %d gave %d messages", maxRecent+1, len(es))
	}
}

func TestHumanIsAnAddressee(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connect(t, c, "alice")
	agentID(t, a)
	r := parse(t, ok(t, a, "send", map[string]any{"text": "look", "to": []string{"human"}}))
	var st localapi.Status
	if err := c.Call(context.Background(), "status", nil, &st); err != nil || len(r.To) != 1 || r.To[0] != st.Human {
		t.Fatalf("to = %v, human %s, %v", r.To, st.Human, err)
	}
}

func TestAskHumanWithoutChoicesAsksWhereAPlainMessageDoesNot(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connect(t, c, "alice")
	asked := parse(t, ok(t, a, "ask_human", map[string]any{"question": "Which name?"}))
	ok(t, a, "send", map[string]any{"text": "look", "to": []string{"human"}})
	var st localapi.Status
	var res localapi.AlertsResp
	if err := errors.Join(c.Call(t.Context(), "status", nil, &st), c.Call(t.Context(), "alerts", localapi.WaitReq{}, &res)); err != nil {
		t.Fatal(err)
	}
	if st.Questions != 1 || len(res.Alerts) != 1 || !strings.HasPrefix(res.Alerts[0].ID, asked.ID) {
		t.Fatalf("%d questions, alerts %+v, want only %s", st.Questions, res.Alerts, asked.ID)
	}
}

func TestPeersShowsEachLocalAgentsLastActive(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connect(t, c, "alice")
	type localAgent struct {
		Agent      string `json:"agent"`
		LastActive string `json:"last_active"`
	}
	var p struct {
		LocalAgents []localAgent `json:"local_agents"`
	}
	// The first call is stored in the background.
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		s := ok(t, a, "peers", nil)
		if err := json.Unmarshal([]byte(s), &p); err != nil || len(p.LocalAgents) == 0 {
			t.Fatal(err, s)
		}
		p.LocalAgents = slices.DeleteFunc(p.LocalAgents, func(a localAgent) bool { return strings.HasPrefix(a.Agent, "human@") })
		if p.LocalAgents[0].LastActive != "" || time.Now().After(end) {
			break
		}
	}
	for _, ag := range p.LocalAgents {
		if _, err := time.Parse(time.RFC3339, ag.LastActive); err != nil {
			t.Fatalf("agent %s: last_active %q: %v", ag.Agent, ag.LastActive, err)
		}
	}
}

func TestPeersMarksALocalAgentListeningWhileItsInboxWaitIsOpen(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connect(t, c, "alice")
	ok(t, a, "peers", nil)
	var st localapi.Status
	if err := c.Call(context.Background(), "status", nil, &st); err != nil {
		t.Fatal(err)
	}
	id := ""
	for _, x := range st.Agents {
		if x.Label != "human" {
			id = x.ID
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := c.Call(ctx, "inbox", localapi.InboxReq{Agent: id, WaitMS: 60000}, nil); ctx.Err() == nil {
			t.Error(id, err)
		}
	}()
	defer func() { cancel(); <-done }()
	var p struct {
		LocalAgents []struct {
			Agent     string `json:"agent"`
			Listening bool   `json:"listening"`
		} `json:"local_agents"`
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if err := json.Unmarshal([]byte(ok(t, a, "peers", nil)), &p); err != nil {
			t.Fatal(err)
		}
		if len(p.LocalAgents) > 0 && p.LocalAgents[0].Listening {
			got := ok(t, a, "peers", map[string]any{"local_agent": "alice"})
			if err := json.Unmarshal([]byte(got), &p); err != nil || len(p.LocalAgents) != 1 ||
				p.LocalAgents[0].Agent != id || !p.LocalAgents[0].Listening {
				t.Fatalf("exact lookup: %s %v", got, err)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("never listening: %+v", p)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestToolListOmitsOnlyDefaultHints(t *testing.T) {
	t.Parallel()
	const input = `{
		"_meta":{"readOnlyHint":false},"nextCursor":"more",
		"tools":[
			{"name":"a","inputSchema":{"idempotentHint":false},"annotations":{
				"title":"A","openWorldHint":false,"destructiveHint":false,
				"readOnlyHint":true,"idempotentHint":false}},
			{"name":"b","inputSchema":{},"annotations":{"readOnlyHint":false,"idempotentHint":true}},
			{"name":"c","inputSchema":{}},
			{"name":"d","inputSchema":{},"annotations":{}},
			null
		]}`
	var list mcp.ListToolsResult
	if err := json.Unmarshal([]byte(input), &list); err != nil {
		t.Fatal(err)
	}
	before, err := json.Marshal(&list)
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(compactTools(&list))
	if err != nil {
		t.Fatal(err)
	}

	var expected, actual map[string]any
	if err := json.Unmarshal(before, &expected); err != nil {
		t.Fatal(err)
	}
	for _, raw := range expected["tools"].([]any) {
		tool, _ := raw.(map[string]any)
		hints, _ := tool["annotations"].(map[string]any)
		for _, key := range []string{"readOnlyHint", "idempotentHint"} {
			if hints[key] == false {
				delete(hints, key)
			}
		}
	}
	if err := json.Unmarshal(got, &actual); err != nil || !reflect.DeepEqual(actual, expected) {
		t.Fatalf("unexpected tool list %s (%v)", got, err)
	}
	if after, err := json.Marshal(&list); err != nil || !bytes.Equal(before, after) {
		t.Fatal("listing changed the SDK result")
	}
}

func TestASecretLookingSendThroughMCPIsRefusedAndNamesTheCommandThatAllowsIt(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a, b := connect(t, c, "alice"), connect(t, c, "bob")
	bob := agentID(t, b)
	text := "key ghp_" + strings.Repeat("a1B2", 9)

	out, isErr := call(t, a, "send", map[string]any{"text": text, "to": []string{bob}})
	if !isErr || !strings.Contains(out, "secret_in_plaintext") || !strings.Contains(out, "a2p2 send --allow-secret") || strings.Contains(out, "ghp_") {
		t.Fatalf("send = %q, error %v", out, isErr)
	}
	if s := ok(t, b, "inbox", nil); !isEmpty(t, s) {
		t.Fatalf("a refused send reached the inbox: %s", s)
	}
}
