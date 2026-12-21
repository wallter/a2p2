package node

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func (n *fnode) waitingSends() int {
	n.t.Helper()
	qs, err := n.st.Requests(context.Background(), "", store.RequestPending)
	if err != nil {
		n.t.Fatal(err)
	}
	return len(qs)
}

func (n *fnode) ask(room, replaces, path string) FileSendResult {
	n.t.Helper()
	n.tick()
	r, err := n.f.RequestSend(context.Background(), FileSend{Draft: Draft{Room: room, Agent: "alice", Text: "see " + filepath.Base(path)}, Replaces: replaces, Files: []string{path}})
	if err != nil {
		n.t.Fatal(err)
	}
	return r
}

func TestAnAgentsFileGoesOutAsAMessageDoesUnlessThePersonWantsToBeAsked(t *testing.T) {
	t.Parallel()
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

func TestAskingFirstSetWhileAFileIsBeingPublishedStopsIt(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a := ns[0]
	room := fileRoom(t, a, ns[1])
	a.askFirst(room, false)
	a.m.testHook = func(p string) error {
		if p == "files:publish" {
			a.askFirst(room, true)
		}
		return nil
	}
	t.Cleanup(func() { a.m.testHook = nil })
	if r := a.ask(room, "", writeSource(t, "x.txt", "x")); r.State != "waiting" || len(a.records(room)) != 0 || a.waitingSends() != 1 {
		t.Fatalf("%+v, %d records", r, len(a.records(room)))
	}
}

func TestAFileThatLooksLikeASecretWaitsForThePerson(t *testing.T) {
	t.Parallel()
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

func TestWhatWentOutAloneIsListedUntilThePersonHasSeenIt(t *testing.T) {
	t.Parallel()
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

func TestASecretListedAfterItsOwnCopyStillWaits(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a := ns[0]
	room := fileRoom(t, a, ns[1])
	a.askFirst(room, false)
	r, err := a.askSend(room, writeSource(t, "copy.txt", "A=1"), writeSource(t, ".env", "A=1"))
	if err != nil || r.State != "waiting" || len(r.Files) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestASendDeclinedWhileItIsPublishedSaysSo(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a := ns[0]
	room := fileRoom(t, a, ns[1])
	a.askFirst(room, false)
	a.m.testHook = func(p string) error {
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
	t.Cleanup(func() { a.m.testHook = nil })
	if r := a.ask(room, "", writeSource(t, "x.txt", "x")); r.State != RequestDeclined || r.Message != "" || len(a.records(room)) != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestADecidedSendKeepsNoTextAndGoesAfterTheRetention(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

func TestAHardLinkedFileWaitsForThePersonInsteadOfGoingOutAlone(t *testing.T) {
	t.Parallel()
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

func TestExpandedSecretScreeningCatchesCredentialsTokensAndMultipleSecrets(t *testing.T) {
	t.Parallel()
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
	pad := strings.Repeat("# harmless header comment\n", 400)
	pad300k := strings.Repeat("a", 300<<10) + "\n"
	boundaryPad := strings.Repeat("b", secretChunk-10) + " "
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

	doc := writeSource(t, "readme.md", "Rotate ghp_ tokens, sk-ant- keys, and AKIA prefixes regularly.")
	if r := a.ask(room, "", doc); r.State != RequestSent {
		t.Fatalf("harmless doc waited: %+v", r)
	}
}

func oldLooksSecretContent(head []byte) bool {
	if len(head) == 0 {
		return false
	}
	lower := bytes.ToLower(head)
	if slices.ContainsFunc(secretTextLower, func(t []byte) bool { return bytes.Contains(lower, t) }) {
		return true
	}
	return oldHasSecretToken(head)
}

func oldHasSecretToken(head []byte) bool {
	for _, tok := range secretTokens {
		off := 0
		for off < len(head) {
			i := bytes.Index(head[off:], tok.prefix)
			if i < 0 {
				break
			}
			pos := off + i
			start := pos + len(tok.prefix)
			if isWordBoundaryBefore(head, pos) && start+tok.minLen <= len(head) {
				ok := true
				for j := 0; j < tok.minLen; j++ {
					if !isTokenChar(head[start+j], tok.kind) {
						ok = false
						break
					}
				}
				if ok {
					return true
				}
			}
			off = pos + 1
		}
	}
	return false
}

func withoutSpecialLetters(b []byte) []byte {
	b = bytes.ReplaceAll(b, []byte("\u0130"), []byte("\x00\x00"))
	return bytes.ReplaceAll(b, []byte("\u212a"), []byte("\x00\x00\x00"))
}

func secretSample(r *rand.Rand, out []byte) []byte {
	const tail = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	noise := []string{" ", "\n", "-", "_", "=", ":", "\"", "a", "Z", "7", "\x00", "\x80", "\xff", "\xc4", "é", "ſ", "\u0130", "\u212a", "@", "`", "\r", "\x7f", "\r\n", "private ", "key", "-----", "sk-", "gh", "AK", "a2"}
	noisy := func(n int) {
		for range n {
			if r.IntN(3) == 0 {
				out = append(out, byte(r.IntN(256)))
			} else {
				out = append(out, noise[r.IntN(len(noise))]...)
			}
		}
	}
	noisy(r.IntN(8))
	for range r.IntN(3) + 1 {
		start := len(out)
		if r.IntN(3) == 0 {
			for _, c := range string(secretTextLower[r.IntN(len(secretTextLower))]) {
				switch {
				case c == 'i' && r.IntN(20) == 0:
					out = append(out, "\u0130"...)
				case c == 'k' && r.IntN(20) == 0:
					out = append(out, "\u212a"...)
				case c >= 'a' && c <= 'z' && r.IntN(2) == 0:
					out = append(out, byte(c-32))
				default:
					out = append(out, byte(c))
				}
			}
		} else {
			tok := secretTokens[r.IntN(len(secretTokens))]
			p := bytes.Clone(tok.prefix)
			if r.IntN(10) == 0 {
				i := r.IntN(len(p))
				if p[i]|0x20 >= 'a' && p[i]|0x20 <= 'z' {
					p[i] ^= 0x20
				}
			}
			out = append(out, p...)
			chars := tail
			if r.IntN(2) == 0 {
				chars = tail[:26] + tail[52:]
			}
			for range max(0, tok.minLen+r.IntN(7)-3) {
				out = append(out, chars[r.IntN(len(chars))])
			}
			if r.IntN(4) == 0 {
				out = append(out, "_-"[r.IntN(2)])
			}
		}
		if r.IntN(8) == 0 && len(out) > start {
			out[start+r.IntN(len(out)-start)] = byte(r.IntN(256))
		}
		noisy(r.IntN(6))
	}
	if r.IntN(10) == 0 {
		out = out[:r.IntN(len(out)+1)]
	}
	return out
}

func checkSecretScan(t *testing.T, in []byte) (content, token bool) {
	t.Helper()
	ref := withoutSpecialLetters(in)
	content, token = looksSecretContent(in), hasSecretToken(in)
	if want := oldLooksSecretContent(ref); content != want {
		t.Fatalf("looksSecretContent(%q) = %v, old scan %v", in, content, want)
	}
	if want := oldHasSecretToken(in); token != want {
		t.Fatalf("hasSecretToken(%q) = %v, old scan %v", in, token, want)
	}
	return content, token
}

func TestSecretScanMatchesThePreviousScan(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(1, 2))
	var in []byte
	const n = 100_000
	var phrases, tokens int
	for i := range 2 * n {
		if i < n {
			in = in[:0]
			for range r.IntN(160) {
				in = append(in, byte(r.IntN(256)))
			}
		} else {
			in = secretSample(r, in[:0])
		}
		content, token := checkSecretScan(t, in)
		if token {
			tokens++
		} else if content {
			phrases++
		}
	}
	if tokens < n/20 || phrases < n/20 || tokens+phrases > n*9/10 {
		t.Fatalf("weak samples: %d token and %d phrase hits of %d", tokens, phrases, n)
	}
}

func TestSecretScanIgnoresOnlyTwoSpecialLettersOfAPhrase(t *testing.T) {
	t.Parallel()
	for c := rune(128); c <= unicode.MaxRune; c++ {
		if unicode.ToLower(c) < 128 && c != '\u0130' && c != '\u212a' {
			t.Errorf("%U also lowers to ASCII", c)
		}
	}
	for _, in := range []string{"pr\u0130vate key-----", "private \u212aey-----", "a2p2 \u0130dentity v3"} {
		if !oldLooksSecretContent([]byte(in)) {
			t.Errorf("the old scan refused %q", in)
		}
		if looksSecretContent([]byte(in)) {
			t.Errorf("%q still counts as a phrase", in)
		}
	}
}

func TestSecretScanMatchesThePreviousScanAcrossChunks(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	r := rand.New(rand.NewPCG(3, 4))
	var secrets [][]byte
	for _, p := range secretTextLower {
		secrets = append(secrets, bytes.ToUpper(p))
	}
	for _, tok := range secretTokens {
		secrets = append(secrets, append(bytes.Clone(tok.prefix), bytes.Repeat([]byte("7"), tok.minLen)...))
	}
	src := filepath.Join(t.TempDir(), "staged")
	n, hits := 0, 0
	for _, s := range secrets {
		starts := []int{secretChunk - len(s), secretChunk - len(s)/2, secretChunk - 1, secretChunk, secretChunk - secretOverlap,
			secretChunk - secretOverlap - 1 - r.IntN(len(s)), 2*secretChunk - len(s)/2}
		for _, at := range starts {
			data := bytes.Repeat([]byte("."), at+len(s)+r.IntN(200))
			copy(data[at:], s)
			if r.IntN(2) == 0 {
				data[at-1] = 'x'
			}
			if err := os.WriteFile(src, data, 0o600); err != nil {
				t.Fatal(err)
			}
			req := fmt.Sprintf("q_%032x", n)
			n++
			if _, err := e.st.StageFile(req, 0, src, 1<<20); err != nil {
				t.Fatal(err)
			}
			want, err := e.st.ScanStaged(req, 0, secretChunk, secretOverlap, oldLooksSecretContent)
			if err != nil {
				t.Fatal(err)
			}
			got, err := e.st.ScanStaged(req, 0, secretChunk, secretOverlap, looksSecretContent)
			if err != nil || got != want {
				t.Fatalf("%q at %d: %v, old scan %v, %v", s, at, got, want, err)
			}
			if got {
				hits++
			}
		}
	}
	if hits < n/2 {
		t.Fatalf("only %d of %d boundary files hit", hits, n)
	}
}

func BenchmarkSecretScan(b *testing.B) {
	random := make([]byte, secretChunk+secretOverlap)
	r := rand.New(rand.NewPCG(5, 6))
	for i := range random {
		random[i] = byte(r.IntN(256))
	}
	var source []byte
	names, err := filepath.Glob("surface*.go")
	if err != nil {
		b.Fatal(err)
	}
	for _, name := range names {
		data, err := os.ReadFile(name)
		if err != nil {
			b.Fatal(err)
		}
		source = append(source, data...)
	}
	source = source[:len(random)]
	pairs := bytes.Repeat([]byte("gh"), len(random)/2)
	for _, in := range []struct {
		name string
		data []byte
	}{{"random", random}, {"source", source}, {"pairs", pairs}} {
		for _, scan := range []struct {
			name  string
			match func([]byte) bool
		}{{"old", oldLooksSecretContent}, {"new", looksSecretContent}} {
			b.Run(in.name+"/"+scan.name, func(b *testing.B) {
				b.SetBytes(int64(len(in.data)))
				for b.Loop() {
					if scan.match(in.data) {
						b.Fatal("hit")
					}
				}
			})
		}
	}
}
