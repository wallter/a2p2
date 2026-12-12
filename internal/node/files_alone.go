package node

// Files go out as messages do (D102): an agent sends them and nobody is
// asked, as nobody is asked for a message, unless the person ticked "ask
// me first" for the room here, or a file looks as if it held a secret.
// What went out alone is listed for the person until they have seen it
// (SentAlone).

import (
	"bytes"
	"context"
	"encoding/json"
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
	secretDirs = []string{".ssh", ".gnupg", ".aws", ".azure", ".kube", ".docker", ".password-store", "gcloud"}
	// .env and every name that starts so is one too.
	secretNames = []string{".netrc", "_netrc", ".npmrc", ".pypirc", ".pgpass", ".git-credentials", "credentials", "credentials.json",
		"id_rsa", "id_dsa", "id_ecdsa", "id_ed25519"}
	secretEnds = []string{".pem", ".key", ".p12", ".pfx", ".kdbx", ".keystore", ".jks", ".ppk"}
	secretText = [][]byte{[]byte("PRIVATE KEY-----"), []byte("PRIVATE KEY BLOCK-----"), []byte("AGE-SECRET-KEY-"), []byte("PuTTY-User-Key-File-")}
)

// secretHead is how much of a file's start is looked at for secretText.
const secretHead = 4 << 10

// looksSecret reports whether the file at path, which starts with head,
// looks as if it held a secret.
func looksSecret(path string, head []byte) bool {
	path = strings.ToLower(filepath.ToSlash(path))
	dir, name := filepath.ToSlash(filepath.Dir(path)), filepath.Base(path)
	return strings.HasPrefix(name, ".env") || slices.Contains(secretNames, name) || slices.Contains(secretEnds, filepath.Ext(name)) ||
		slices.ContainsFunc(strings.Split(dir, "/"), func(d string) bool { return slices.Contains(secretDirs, d) }) ||
		slices.ContainsFunc(secretText, func(t []byte) bool { return bytes.Contains(head, t) })
}

// secretOf is the name of file n staged for request id if it looks as if it
// held a secret, or cannot be looked at; "" if not. Both names count: the one
// asked for and, for a link, the one it led to.
func (f *Files) secretOf(id string, n int, asked, path string) string {
	head, err := f.m.st.StagedHead(id, n, secretHead)
	for _, p := range []string{asked, path} {
		if err != nil || looksSecret(p, head) {
			return filepath.Base(p)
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
	if d.Secret != "" {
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
	qs, err := s.m.st.Requests(ctx, "", store.RequestApproved)
	if err != nil {
		return nil, err
	}
	var out []FilesSentAlone
	seen := map[string]map[string]string{}
	for _, q := range slices.Backward(qs) {
		if len(out) == sentAloneMax {
			break
		}
		var d store.SendDraft
		if q.Kind != store.RequestSendFiles || q.AllowedBy == "" || json.Unmarshal([]byte(q.Draft), &d) != nil || d.Agent == HumanLabel {
			continue
		}
		if seen[q.Room] == nil {
			if err := s.m.st.View(ctx, func(rd *store.Reader) (err error) {
				seen[q.Room], err = rd.Receipts(HumanLabel, q.Room)
				return err
			}); err != nil {
				return nil, err
			}
		}
		if _, ok := seen[q.Room][requestMark(q.ID)]; ok {
			continue
		}
		x := FilesSentAlone{Request: q.ID, Agent: d.Agent, Room: q.Room, Message: sentID(q, d), At: q.DecidedAt}
		if x.RoomLabel, err = s.roomLabel(ctx, q.Room); err != nil {
			return nil, err
		}
		for _, df := range d.Files {
			x.Files = append(x.Files, core.FileRef{Name: df.Name, Size: df.Size})
		}
		out = append(out, x)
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
			err = s.m.st.Show(ctx, HumanLabel, q.Room, []store.Shown{{Key: requestMark(id), Msg: id}})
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
