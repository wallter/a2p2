package node

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

var (
	secretDirs = []string{".ssh", ".gnupg", ".aws", ".azure", ".kube", ".docker", ".password-store", "gcloud", ".pki", ".vault"}

	secretNames = []string{".netrc", "_netrc", ".npmrc", ".pypirc", ".pgpass", ".my.cnf", ".s3cfg", ".boto",
		".git-credentials", ".vault-token", ".credentials.json", "credentials", "credentials.json",
		"auth.json", "oauth_creds.json", "application_default_credentials.json", "kubeconfig",
		"id_rsa", "id_dsa", "id_ecdsa", "id_ed25519", "id_ed25519_sk", "id_ecdsa_sk", "identity.key",
		".bash_history", ".zsh_history", ".python_history", ".node_repl_history", ".psql_history", ".mysql_history",
		".claude.json"}
	secretPaths = []string{"/.config/gh/hosts.yml", "/.a2p2/identity", "/.a2p2/daemon.token", "/.a2p2/state.db", "/.a2p2/a2p2.db"}
	secretEnds  = []string{".pem", ".key", ".p12", ".pfx", ".kdbx", ".keystore", ".jks", ".ppk", ".pkcs12", ".ovpn"}

	secretTextLower = [][]byte{
		[]byte("private key-----"),
		[]byte("private key block-----"),
		[]byte("age-secret-key-"),
		[]byte("putty-user-key-file-"),
		[]byte("a2p2 identity v"),
	}

	secretTokens = []secretToken{
		{[]byte("AKIA"), 16, tokenUpperAlnum},
		{[]byte("ASIA"), 16, tokenUpperAlnum},
		{[]byte("ghp_"), 20, tokenWord},
		{[]byte("gho_"), 20, tokenWord},
		{[]byte("ghu_"), 20, tokenWord},
		{[]byte("ghs_"), 20, tokenWord},
		{[]byte("ghr_"), 20, tokenWord},
		{[]byte("github_pat_"), 20, tokenWord},
		{[]byte("xoxb-"), 10, tokenDashAlnum},
		{[]byte("xoxp-"), 10, tokenDashAlnum},
		{[]byte("xoxa-"), 10, tokenDashAlnum},
		{[]byte("xoxr-"), 10, tokenDashAlnum},
		{[]byte("sk-ant-"), 20, tokenDashWord},
		{[]byte("sk-proj-"), 20, tokenDashWord},
		{[]byte("sk-live-"), 20, tokenDashWord},
		{[]byte("sk_live_"), 20, tokenWord},
		{[]byte("sk_test_"), 20, tokenWord},
		{[]byte("rk_live_"), 20, tokenWord},
		{[]byte("sk-svcacct-"), 20, tokenDashWord},
		{[]byte("AIza"), 35, tokenDashWord},
		{[]byte("glpat-"), 20, tokenDashWord},
		{[]byte("npm_"), 30, tokenAlnum},
		{[]byte("AGE-SECRET-KEY-1"), 50, tokenUpperAlnum},
	}
)

type secretToken struct {
	prefix []byte
	minLen int
	kind   tokenCharClass
}

type tokenCharClass uint8

const (
	tokenUpperAlnum tokenCharClass = iota
	tokenAlnum
	tokenWord
	tokenDashAlnum
	tokenDashWord
)

func isTokenChar(b byte, cls tokenCharClass) bool {
	if b >= '0' && b <= '9' || b >= 'A' && b <= 'Z' {
		return true
	}
	if cls == tokenUpperAlnum {
		return false
	}
	if b >= 'a' && b <= 'z' {
		return true
	}
	switch cls {
	case tokenWord:
		return b == '_'
	case tokenDashAlnum:
		return b == '-'
	case tokenDashWord:
		return b == '_' || b == '-'
	}
	return false
}

func isWordBoundaryBefore(head []byte, idx int) bool {
	if idx == 0 {
		return true
	}
	b := head[idx-1]
	return !(b >= '0' && b <= '9' || b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b == '_')
}

type secretStart struct {
	phrases [][]byte
	tokens  []secretToken
}

var secretStarts, secretStartAt = func() (starts []secretStart, at *[1 << 16]uint8) {
	starts, at = make([]secretStart, 1), new([1 << 16]uint8)
	start := func(p []byte) *secretStart {
		pair := secretPair(p[0], p[1])
		if at[pair] == 0 {
			at[pair] = uint8(len(starts))
			starts = append(starts, secretStart{})
		}
		return &starts[at[pair]]
	}
	for _, p := range secretTextLower {
		s := start(p)
		s.phrases = append(s.phrases, p)
	}
	for _, tok := range secretTokens {
		s := start(tok.prefix)
		s.tokens = append(s.tokens, tok)
	}
	return starts, at
}()

func secretPair(a, b byte) uint16 { return uint16(a|0x20)<<8 | uint16(b|0x20) }

func looksSecretContent(head []byte) bool { return scanSecrets(head, true) }

func hasSecretToken(head []byte) bool { return scanSecrets(head, false) }

func scanSecrets(head []byte, phrases bool) bool {
	if len(head) < 2 {
		return false
	}
	pair := uint16(head[0] | 0x20)
	for i, b := range head[1:] {
		pair = pair<<8 | uint16(b|0x20)
		n := secretStartAt[pair]
		if n == 0 {
			continue
		}
		s := &secretStarts[n]
		if phrases && phraseAt(head[i:], s.phrases) || tokenAt(head, i, s.tokens) {
			return true
		}
	}
	return false
}

func phraseAt(rest []byte, phrases [][]byte) bool {
next:
	for _, p := range phrases {
		if len(rest) < len(p) {
			continue
		}
		for j, want := range p {
			c := rest[j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != want {
				continue next
			}
		}
		return true
	}
	return false
}

func tokenAt(head []byte, pos int, tokens []secretToken) bool {
next:
	for i := range tokens {
		tok := &tokens[i]
		start := pos + len(tok.prefix)
		if start+tok.minLen > len(head) || !bytes.HasPrefix(head[pos:], tok.prefix) || !isWordBoundaryBefore(head, pos) {
			continue
		}
		for _, c := range head[start : start+tok.minLen] {
			if !isTokenChar(c, tok.kind) {
				continue next
			}
		}
		return true
	}
	return false
}

const (
	secretChunk   = 64 << 10
	secretOverlap = 128
)

func looksSecretPath(path string) bool {
	path = strings.ToLower(filepath.ToSlash(path))
	dir, name := filepath.ToSlash(filepath.Dir(path)), filepath.Base(path)
	norm := "/" + strings.TrimPrefix(path, "/")
	return strings.HasPrefix(name, ".env") || strings.HasSuffix(name, ".env") ||
		strings.HasPrefix(name, "terraform.tfstate") ||
		slices.Contains(secretNames, name) || slices.Contains(secretEnds, filepath.Ext(name)) ||
		slices.ContainsFunc(secretPaths, func(s string) bool { return strings.HasSuffix(norm, s) }) ||
		slices.ContainsFunc(strings.Split(dir, "/"), func(d string) bool { return slices.Contains(secretDirs, d) })
}

func (f *Files) secretOf(id string, n int, asked, path string) string {
	for _, p := range []string{asked, path} {
		if looksSecretPath(p) {
			return filepath.Base(p)
		}
	}
	hit, err := f.m.st.ScanStaged(id, n, secretChunk, secretOverlap, looksSecretContent)
	if err != nil || hit {
		return filepath.Base(asked)
	}
	return ""
}

func addSecretName(dst *string, name string) {
	if name == "" {
		return
	}
	if *dst == "" {
		*dst = name
		return
	}
	for existing := range strings.SplitSeq(*dst, ", ") {
		if existing == name {
			return
		}
	}
	*dst += ", " + name
}

func hardLinkedFile(d store.SendDraft) string {
	for _, df := range d.Files {
		if !df.Kept && df.Links > 1 {
			return df.Name
		}
	}
	return ""
}

func sentID(q store.Request, d store.SendDraft) string {
	if d.Replaces != "" {
		return d.Replaces
	}
	return q.Entries
}

var errLeftToPerson = errors.New("left to the person")

// sendAlone sends without asking the person and returns the ID of the record.
func (f *Files) sendAlone(ctx context.Context, q store.Request, d store.SendDraft) (string, error) {
	if d.Secret != "" || hardLinkedFile(d) != "" {
		return "", errLeftToPerson
	}
	c, err := f.confirmSend(ctx, q, sendApproval{yes: true, alone: d.Agent})
	return c.Entry, err
}

func asksFirst(v *roomView, room string) error {
	ask, err := v.rd.FilesAsk(room)
	if err == nil && ask {
		err = errLeftToPerson
	}
	return err
}

type FilesSentAlone struct {
	Request   string
	Agent     string
	Room      string
	RoomLabel string
	Message   string
	At        time.Time
	Files     []core.FileRef
}

const sentAloneMax = 50

func (s *Surface) SentAlone(ctx context.Context) ([]FilesSentAlone, error) {
	var out []FilesSentAlone
	err := s.m.st.View(ctx, func(rd *store.Reader) error {
		return rd.SentAlone(HumanLabel, func(q store.Request, d store.SendDraft) bool {
			if d.Agent == HumanLabel {
				return true
			}
			x := FilesSentAlone{Request: q.ID, Agent: d.Agent, Room: q.Room, Message: sentID(q, d), At: q.DecidedAt}
			for _, df := range d.Files {
				x.Files = append(x.Files, core.FileRef{Name: df.Name, Size: df.Size})
			}
			out = append(out, x)
			return len(out) < sentAloneMax
		})
	})
	if err != nil || len(out) == 0 {
		return nil, err
	}
	labels, err := s.roomLabels(ctx)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].RoomLabel = labels[out[i].Room]
	}
	return out, nil
}

func (s *Surface) SeenSentAlone(ctx context.Context, ids []string) error {
	for _, id := range ids {
		q, err := s.m.st.GetRequest(ctx, id)
		if errors.Is(err, store.ErrNotFound) || err == nil && (q.Kind != store.RequestSendFiles || q.AllowedBy == "") {
			continue
		}
		if err == nil {
			err = s.m.st.Show(ctx, HumanLabel, q.Room, []store.Shown{{Key: store.RequestMarkKey(id), Msg: id}})
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Surface) AskBeforeFiles(ctx context.Context, room string, ask bool) (RoomFilesView, error) {
	id, err := s.ResolveRoom(ctx, room)
	if err != nil {
		return RoomFilesView{}, err
	}
	if s.r != nil {
		if err := s.r.setAsideErr(id); err != nil {
			return RoomFilesView{}, err
		}
	}
	if err := s.m.st.SetFilesAsk(ctx, id, ask); err != nil {
		return RoomFilesView{}, err
	}
	slog.Info("asking before files are sent was set", "room", id, "ask", ask)
	return s.RoomFiles(ctx, id, "")
}
