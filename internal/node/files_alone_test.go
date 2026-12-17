package node

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// waitingSends is how many sends with files wait for n's person.
func (n *fnode) waitingSends() int {
	n.t.Helper()
	qs, err := n.st.Requests(context.Background(), "", store.RequestPending)
	if err != nil {
		n.t.Fatal(err)
	}
	return len(qs)
}

// ask is RequestSend of one file by alice, replacing the message replaces.
func (n *fnode) ask(room, replaces, path string) FileSendResult {
	n.t.Helper()
	n.tick()
	r, err := n.f.RequestSend(context.Background(), FileSend{Draft: Draft{Room: room, Agent: "alice", Text: "see " + filepath.Base(path)}, Replaces: replaces, Files: []string{path}})
	if err != nil {
		n.t.Fatal(err)
	}
	return r
}

// Requirements: L1, P3 (D102): an agent's file goes out as its messages do,
// a replacement too, the other computer gets the bytes, and nothing waits
// for the person. Where the person wants to be asked, it waits again.
func TestAnAgentsFileGoesOutAsAMessageDoesUnlessThePersonWantsToBeAsked(t *testing.T) {
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	a.askFirst(room, false)
	res := a.ask(room, "", writeSource(t, "report.txt", "the report"))
	if res.State != RequestSent || res.Message == "" || a.waitingSends() != 0 {
		t.Fatalf("sent: %+v, %d waiting", res, a.waitingSends())
	}
	b.pullAll(room, a)
	b.tickFiles()
	b.inbox(room, "agent-b")
	if r, err := b.fetch(room, "agent-b", core.SHA384Hex([]byte("the report"))); err != nil || r.State != FetchHere {
		t.Fatalf("fetch: %+v %v", r, err)
	}
	// a replacement answers with the id of the message, which every other
	// call takes, not with its own record's
	for _, text := range []string{"the second report", "the third report"} {
		r := a.ask(room, res.Message, writeSource(t, "report2.txt", text))
		if r.State != RequestSent || r.Message != res.Message {
			t.Fatalf("a replacement: %+v", r)
		}
		if f, err := a.f.Fetch(context.Background(), FetchOpts{Agent: "alice", Room: room, Message: r.Message, SHA384: core.SHA384Hex([]byte(text))}); err != nil || f.State != FetchHere {
			t.Fatalf("fetch by the id answered: %+v %v", f, err)
		}
	}
	a.askFirst(room, true)
	n := len(a.records(room))
	if r := a.ask(room, "", writeSource(t, "third.txt", "third")); r.State != "waiting" || r.Message != "" || a.waitingSends() != 1 || len(a.records(room)) != n {
		t.Fatalf("with ask first: %+v, %d waiting", r, a.waitingSends())
	}
}

// A person who wants to be asked while a send is being published is asked:
// the setting is read in the transaction that writes the message.
func TestAskingFirstSetWhileAFileIsBeingPublishedStopsIt(t *testing.T) {
	ns := filesNet(t, "a", "b")
	a := ns[0]
	room := fileRoom(t, a, ns[1])
	a.askFirst(room, false)
	testHook = func(p string) error {
		if p == "files:publish" {
			a.askFirst(room, true)
		}
		return nil
	}
	t.Cleanup(func() { testHook = nil })
	if r := a.ask(room, "", writeSource(t, "x.txt", "x")); r.State != "waiting" || len(a.records(room)) != 0 || a.waitingSends() != 1 {
		t.Fatalf("%+v, %d records", r, len(a.records(room)))
	}
}

// A file that looks as if it held a secret waits for the person, by its
// name, the directory it is in or, copied elsewhere, what it starts with;
// the request says why, and the person's approval still sends it.
func TestAFileThatLooksLikeASecretWaitsForThePerson(t *testing.T) {
	ns := filesNet(t, "a", "b")
	a := ns[0]
	room := fileRoom(t, a, ns[1])
	a.askFirst(room, false)
	dir := filepath.Join(t.TempDir(), ".ssh")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	inSSH := filepath.Join(dir, "config")
	if err := os.WriteFile(inSSH, []byte("Host x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// a link that says what it is, to a name that does not
	link := filepath.Join(t.TempDir(), ".env")
	if err := os.Symlink(writeSource(t, "runtime.conf", "PASSWORD=x"), link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{inSSH, link, writeSource(t, ".env.local", "A=1"), writeSource(t, "Server.PEM", "x"),
		writeSource(t, "notes.txt", "-----BEGIN OPENSSH PRIVATE KEY-----\nabc")} {
		r := a.ask(room, "", p)
		if r.State != "waiting" {
			t.Fatalf("%s went out: %+v", p, r)
		}
		q, err := a.st.GetRequest(context.Background(), r.Request)
		if err != nil {
			t.Fatal(err)
		}
		v, err := (&Surface{m: a.m, r: a.r}).Describe(context.Background(), q)
		if err != nil || !strings.Contains(v.Warning, filepath.Base(p)) || !strings.Contains(v.Warning, "secret") {
			t.Fatalf("%s: the person is told %q, %v", p, v.Warning, err)
		}
		if c, err := a.f.ApproveSend(context.Background(), r.Request, r.Terms); err != nil || c.State != store.RequestApproved {
			t.Fatalf("approve: %+v %v", c, err)
		}
	}
	for _, p := range []string{"environment.txt", "keys.go", "ssh.md"} {
		if r := a.ask(room, "", writeSource(t, p, p)); r.State != RequestSent {
			t.Fatalf("%s waits: %+v", p, r)
		}
	}
}

// What agents sent with nobody asked is listed for the person until they
// have seen it; what they approved themselves is not, and the sender's
// inbox does not repeat what the send answered.
func TestWhatWentOutAloneIsListedUntilThePersonHasSeenIt(t *testing.T) {
	ns := filesNet(t, "a", "b")
	a := ns[0]
	room := fileRoom(t, a, ns[1])
	ctx, s := context.Background(), &Surface{m: a.m, r: a.r}
	a.sendFiles(room, "alice", "approved", writeSource(t, "approved.txt", "1"))
	a.askFirst(room, false)
	r := a.ask(room, "", writeSource(t, "alone.txt", "22"))
	xs, err := s.SentAlone(ctx)
	if err != nil || len(xs) != 1 || xs[0].Message != r.Message || xs[0].Agent != "alice" || xs[0].RoomLabel != "team" ||
		len(xs[0].Files) != 1 || xs[0].Files[0].Name != "alone.txt" || xs[0].Files[0].Size != 2 {
		t.Fatalf("%+v %v", xs, err)
	}
	if err := s.SeenSentAlone(ctx, []string{r.Request, "q_none"}); err != nil {
		t.Fatal(err)
	}
	if xs, err := s.SentAlone(ctx); err != nil || len(xs) != 0 {
		t.Fatalf("after it was seen: %+v %v", xs, err)
	}
}

// The same bytes under a plain name and under the name of a secret are
// staged once, and the secret's name still counts.
func TestASecretListedAfterItsOwnCopyStillWaits(t *testing.T) {
	ns := filesNet(t, "a", "b")
	a := ns[0]
	room := fileRoom(t, a, ns[1])
	a.askFirst(room, false)
	r, err := a.askSend(room, writeSource(t, "copy.txt", "A=1"), writeSource(t, ".env", "A=1"))
	if err != nil || r.State != "waiting" || len(r.Files) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
}

// The person may decide a send while it is being published: the answer is
// what they decided, not that it waits.
func TestASendDeclinedWhileItIsPublishedSaysSo(t *testing.T) {
	ns := filesNet(t, "a", "b")
	a := ns[0]
	room := fileRoom(t, a, ns[1])
	a.askFirst(room, false)
	testHook = func(p string) error {
		if p != "files:publish" {
			return nil
		}
		qs, err := a.st.Requests(context.Background(), room, store.RequestPending)
		if err != nil || len(qs) != 1 {
			t.Errorf("%+v %v", qs, err)
			return err
		}
		return a.st.DecideSend(context.Background(), qs[0].ID, store.RequestDeclined, "", a.m.now())
	}
	t.Cleanup(func() { testHook = nil })
	if r := a.ask(room, "", writeSource(t, "x.txt", "x")); r.State != RequestDeclined || r.Message != "" || len(a.records(room)) != 0 {
		t.Fatalf("%+v", r)
	}
}

// A decided send keeps no copy of the message's text, which a withdrawal or
// the expiry of the message would miss, and goes itself after the retention.
func TestADecidedSendKeepsNoTextAndGoesAfterTheRetention(t *testing.T) {
	ns := filesNet(t, "a", "b")
	a := ns[0]
	room := fileRoom(t, a, ns[1])
	_, res := a.sendFiles(room, "alice", "only for you", writeSource(t, "x.txt", "x"))
	q, err := a.st.GetRequest(context.Background(), res.Request)
	if err != nil || q.Draft == "" || strings.Contains(q.Draft, "only for you") || !strings.Contains(q.Draft, "x.txt") {
		t.Fatalf("%q %v", q.Draft, err)
	}
	if _, err := a.st.ExpireText(context.Background(), a.clock.Add(store.Retention), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := a.st.GetRequest(context.Background(), res.Request); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("still there: %v", err)
	}
}

func TestSentAloneFillsThePageAfterDismissal(t *testing.T) {
	ns := filesNet(t, "a", "b")
	a := ns[0]
	room := fileRoom(t, a, ns[1])
	a.askFirst(room, false)
	s := &Surface{m: a.m, r: a.r}
	path := writeSource(t, "notes.txt", "notes")
	var ids []string
	for range sentAloneMax + 1 {
		r := a.ask(room, "", path)
		if r.State != RequestSent {
			t.Fatal(r)
		}
		ids = append(ids, r.Request)
	}
	for last := sentAloneMax; last >= sentAloneMax-1; last-- {
		xs, err := s.SentAlone(t.Context())
		if err != nil || len(xs) != sentAloneMax {
			t.Fatalf("got %d sends, want %d: %v", len(xs), sentAloneMax, err)
		}
		for i, x := range xs {
			if x.Request != ids[last-i] || x.RoomLabel != "team" {
				t.Fatalf("send %d = %+v, want %s in team", i, x, ids[last-i])
			}
		}
		if err := s.SeenSentAlone(t.Context(), []string{xs[0].Request}); err != nil {
			t.Fatal(err)
		}
	}
}

// A hard-linked file has another path on disk that cannot be checked against
// secret path rules, so it must wait for the person rather than go out alone.
func TestAHardLinkedFileWaitsForThePersonInsteadOfGoingOutAlone(t *testing.T) {
	ns := filesNet(t, "a", "b")
	a := ns[0]
	room := fileRoom(t, a, ns[1])
	a.askFirst(room, false)
	p := writeSource(t, "notes.txt", "innocent looking text")
	if err := os.Link(p, filepath.Join(t.TempDir(), "other.env")); err != nil {
		t.Fatal(err)
	}
	r := a.ask(room, "", p)
	if r.State != "waiting" || a.waitingSends() != 1 {
		t.Fatalf("hard-linked file went out alone: %+v", r)
	}
	q, err := a.st.GetRequest(context.Background(), r.Request)
	if err != nil {
		t.Fatal(err)
	}
	v, err := (&Surface{m: a.m, r: a.r}).Describe(context.Background(), q)
	if err != nil || !strings.Contains(v.Warning, "notes.txt") || !strings.Contains(v.Warning, "more than one name on disk") {
		t.Fatalf("hard-linked warning: %q %v", v.Warning, err)
	}
	if c, err := a.f.ApproveSend(context.Background(), r.Request, r.Terms); err != nil || c.State != store.RequestApproved {
		t.Fatalf("approve hard-linked file: %+v %v", c, err)
	}
}

// Expanded secret screening catches *.env, AI-harness/cloud credential files,
// tokens past the first 4 KiB, case-insensitive PEM headers, a2p2 identity
// copies, and multi-file secret sends without flagging short prose mentions.
func TestExpandedSecretScreeningCatchesCredentialsTokensAndMultipleSecrets(t *testing.T) {
	ns := filesNet(t, "a", "b")
	a := ns[0]
	room := fileRoom(t, a, ns[1])
	a.askFirst(room, false)

	mk := func(rel, body string) string {
		t.Helper()
		p := filepath.Join(t.TempDir(), rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	pad := strings.Repeat("# harmless header comment\n", 400) // ~10 KiB (> old 4 KiB window)
	pad300k := strings.Repeat("a", 300<<10) + "\n"            // 300 KiB (> 256 KiB)
	boundaryPad := strings.Repeat("b", secretChunk-10) + " "  // token straddles exact 64 KiB chunk edge
	cases := []struct {
		name string
		path string
	}{
		{"suffix_env", writeSource(t, "prod.env", "FOO=bar")},
		{"tfstate", writeSource(t, "terraform.tfstate.backup", "{}")},
		{"codex_auth", mk(filepath.Join(".codex", "auth.json"), `{"token":"x"}`)},
		{"gemini_oauth", mk(filepath.Join(".gemini", "oauth_creds.json"), `{"token":"x"}`)},
		{"claude_creds", mk(filepath.Join(".claude", ".credentials.json"), `{"token":"x"}`)},
		{"gh_hosts", mk(filepath.Join(".config", "gh", "hosts.yml"), "github.com:\n")},
		{"bash_history", writeSource(t, ".bash_history", "export SECRET=1\n")},
		{"sk_key", writeSource(t, "id_ed25519_sk", "key")},
		{"past_4k_pem_lower", writeSource(t, "dump.txt", pad+"-----begin private key-----\nabc")},
		{"past_300k_pem", writeSource(t, "big.txt", pad300k+"-----BEGIN OPENSSH PRIVATE KEY-----\nabc")},
		{"chunk_boundary_token", writeSource(t, "split.txt", boundaryPad+"ghp_0123456789abcdefghij0123456789abcdef\n")},
		{"a2p2_identity_copy", writeSource(t, "copied.txt", "a2p2 identity v3\nabc")},
		{"aws_key", writeSource(t, "cfg.txt", "key=AKIAIOSFODNN7EXAMPLE\n")},
		{"github_pat", writeSource(t, "tok.txt", "token: ghp_0123456789abcdefghij0123456789abcdef")},
		{"anthropic_key", writeSource(t, "env.txt", "API=sk-ant-api03-0123456789abcdefghij012345")},
		{"slack_token", writeSource(t, "bot.txt", "xoxb-1234567890-1234567890")},
	}
	for _, tc := range cases {
		r := a.ask(room, "", tc.path)
		if r.State != "waiting" {
			t.Fatalf("%s (%s) went out alone: %+v", tc.name, tc.path, r)
		}
		if err := a.st.DecideSend(context.Background(), r.Request, store.RequestDeclined, "", a.m.now()); err != nil {
			t.Fatalf("decline %s: %v", tc.name, err)
		}
	}

	// Multiple secret files in one send must list both in the warning.
	r, err := a.askSend(room, writeSource(t, ".env", "A=1"), writeSource(t, "id_rsa", "B=2"))
	if err != nil || r.State != "waiting" {
		t.Fatalf("multi-secret send: %+v %v", r, err)
	}
	q, err := a.st.GetRequest(context.Background(), r.Request)
	if err != nil {
		t.Fatal(err)
	}
	v, err := (&Surface{m: a.m, r: a.r}).Describe(context.Background(), q)
	if err != nil || !strings.Contains(v.Warning, ".env") || !strings.Contains(v.Warning, "id_rsa") {
		t.Fatalf("multi-secret warning missed a file: %q %v", v.Warning, err)
	}

	// Harmless docs mentioning token prefixes without real token lengths still go out alone.
	doc := writeSource(t, "readme.md", "Rotate ghp_ tokens, sk-ant- keys, and AKIA prefixes regularly.")
	if r := a.ask(room, "", doc); r.State != RequestSent {
		t.Fatalf("harmless doc waited: %+v", r)
	}
}
