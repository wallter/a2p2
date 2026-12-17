package node

// Files go out as messages do (D102): an agent sends them and nobody is
// asked, as nobody is asked for a message, unless the person ticked "ask
// me first" for the room here, or a file looks as if it held a secret.
// What went out alone is listed for the person until they have seen it
// (SentAlone).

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

// What a file that holds a secret usually looks like: the directory it is
// in, its name, its ending, or the first secretHead bytes of it, which
// tell also after it was copied elsewhere. It stops mistakes, not an agent
// that means harm: that one can change the bytes, or send them as text.
var (
	secretDirs = []string{".ssh", ".gnupg", ".aws", ".azure", ".kube", ".docker", ".password-store", "gcloud", ".pki", ".vault"}
	// .env, names starting or ending with .env, and terraform.tfstate* are matched too.
	secretNames = []string{".netrc", "_netrc", ".npmrc", ".pypirc", ".pgpass", ".my.cnf", ".s3cfg", ".boto",
		".git-credentials", ".vault-token", ".credentials.json", "credentials", "credentials.json",
		"auth.json", "oauth_creds.json", "application_default_credentials.json", "kubeconfig",
		"id_rsa", "id_dsa", "id_ecdsa", "id_ed25519", "id_ed25519_sk", "id_ecdsa_sk", "identity.key",
		".bash_history", ".zsh_history", ".python_history", ".node_repl_history", ".psql_history", ".mysql_history",
		".claude.json"}
	secretPaths = []string{"/.config/gh/hosts.yml", "/.a2p2/identity", "/.a2p2/daemon.token", "/.a2p2/state.db", "/.a2p2/a2p2.db"}
	secretEnds  = []string{".pem", ".key", ".p12", ".pfx", ".kdbx", ".keystore", ".jks", ".ppk", ".pkcs12", ".ovpn"}
	// Case-insensitive markers checked on a lowercased copy of head.
	secretTextLower = [][]byte{
		[]byte("private key-----"),
		[]byte("private key block-----"),
		[]byte("age-secret-key-"),
		[]byte("putty-user-key-file-"),
		[]byte("a2p2 identity v"),
	}
	// High-confidence structured token prefixes (prefix + minimum trailing token chars).
	secretTokens = []struct {
		prefix []byte
		minLen int
		kind   tokenCharClass
	}{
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
		{[]byte("sk-svcacct-"), 20, tokenDashWord},
		{[]byte("AIza"), 35, tokenDashWord},
		{[]byte("glpat-"), 20, tokenDashWord},
		{[]byte("npm_"), 30, tokenAlnum},
	}
)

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

func looksSecretContent(head []byte) bool {
	if len(head) == 0 {
		return false
	}
	lower := bytes.ToLower(head)
	if slices.ContainsFunc(secretTextLower, func(t []byte) bool { return bytes.Contains(lower, t) }) {
		return true
	}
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

// secretChunk and secretOverlap bound the sliding window used to scan a
// staged file's full content without loading large attachments into memory.
const (
	secretChunk   = 64 << 10
	secretOverlap = 128
)

// looksSecretPath reports whether path looks as if it named a secret file or
// lived in a secret directory.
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

// secretOf is the name of file n staged for request id if it looks as if it
// held a secret, or cannot be looked at; "" if not. Both names count: the one
// asked for and, for a link, the one it led to, followed by a streaming scan
// of the whole staged file.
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

// addSecretName appends name to a comma-separated list of flagged secret file
// names without duplicating an existing entry.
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

// hardLinkedFile returns the name of the first newly staged file in d that has
// more than one name on disk (a hard link), so its other path could not be
// checked against secret path rules; "" if none.
func hardLinkedFile(d store.SendDraft) string {
	for _, df := range d.Files {
		if !df.Kept && df.Links > 1 {
			return df.Name
		}
	}
	return ""
}

// sentID is the id that names the message of the approved send q: for a
// replacement the message replaced, as every other call takes it.
func sentID(q store.Request, d store.SendDraft) string {
	if d.Replaces != "" {
		return d.Replaces
	}
	return q.Entries
}

// errLeftToPerson: a send does not go out alone, or met what only a
// person's decision may close; the request waits.
var errLeftToPerson = errors.New("left to the person")

// sendAlone publishes the send of request q with nobody asked, on the path
// of a person's approval, so every check of one still runs. It returns the
// message's id; on any error nothing was sent and the request waits.
func (f *Files) sendAlone(ctx context.Context, q store.Request, d store.SendDraft) (string, error) {
	if d.Secret != "" || hardLinkedFile(d) != "" {
		return "", errLeftToPerson
	}
	c, err := f.confirmSend(ctx, q, sendApproval{yes: true, alone: d.Agent})
	q.Entries = c.Entry
	return sentID(q, d), err
}

// asksFirst is errLeftToPerson when the person wants to be asked before
// files go into room. It is read in the transaction that publishes.
func asksFirst(v *roomView, room string) error {
	ask, err := v.rd.FilesAsk(room)
	if err == nil && ask {
		err = errLeftToPerson
	}
	return err
}

// FilesSentAlone is one send with files that went out with nobody asked.
type FilesSentAlone struct {
	Request   string
	Agent     string // its label on this computer
	Room      string
	RoomLabel string
	Message   string
	At        time.Time
	Files     []core.FileRef // name and size
}

// sentAloneMax is the most SentAlone lists: the rest follow once these were
// seen.
const sentAloneMax = 50

// SentAlone lists the sends with files that agents here made with nobody
// asked and the person has not marked as seen, the newest first.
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

// SeenSentAlone records that the person saw the sends of requests ids, as
// SentAlone listed them. An id that is none of them is passed over.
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

// AskBeforeFiles sets whether the person is asked before agents on this
// computer send files into room: a person's decision, as the files
// setting is (RoomFiles); no agent tool reaches it.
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
	if err := s.m.st.SetFilesAsk(ctx, id, ask, s.m.now()); err != nil {
		return RoomFilesView{}, err
	}
	slog.Info("asking before files are sent was set", "room", id, "ask", ask)
	return s.RoomFiles(ctx, id, "")
}
