package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/wallter/a2p2/internal/display"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

const EntryRequest = "request"

const (
	RequestSent     = "sent"
	RequestDeclined = "declined"
)

var errNoFiles = codedErr(ErrorUnavailable, "files are not available on this daemon")

type FileSent struct {
	FileSendResult
	Label         string
	OnlyMachine   bool
	ToOmitted     int
	NotRegistered []core.Addressee
	NotSeen       []core.Addressee
	Quiet         []QuietMachine
}

func (s *Surface) SendFiles(ctx context.Context, in SendInput, files []string) (FileSent, error) {
	if err := checkSecretText(in.Text, in.Choices, in.AllowSecret); err != nil {
		return FileSent{}, err
	}
	if err := CheckReplyOptions(in.ReplyTo, in.ReplyVersion, in.Thread, true); err != nil {
		return FileSent{}, err
	}
	if in.ClientRef != "" {

		return FileSent{}, userErr("a send with files takes no client_ref")
	}
	if s.r.files == nil {
		return FileSent{}, errNoFiles
	}
	label, err := s.label(in.Agent)
	if err != nil {
		return FileSent{}, err
	}
	if err := s.resolveIDs(ctx, &in.ReplyTo, &in.Replaces); err != nil {
		return FileSent{}, err
	}
	if len(in.Choices) > 0 {
		return FileSent{}, userErr("a send with files carries no choices")
	}
	if strings.TrimSpace(in.Text) == "" {
		return FileSent{}, userErr("text must not be empty: a send with files has text, and a withdraw has no files")
	}
	in.takeAll()
	route, err := s.sendRoom(ctx, label, in.Room, in.Replaces, in.ReplyTo, "", in.To)
	if err != nil {
		return FileSent{}, err
	}
	room := route.room
	d := Draft{Room: room, Agent: label, Text: in.Text, ReplyTo: in.ReplyTo, AskHandled: in.AskHandled}
	omitted := 0
	if in.Replaces != "" {
		if in.ReplyTo != "" || len(in.To) > 0 || in.AskHandled {
			return FileSent{}, userErr("replaces takes only new text and files: the addressees and parent stay as they were")
		}
	} else {
		if err := s.addressTo(ctx, route, in.To, &d); err != nil {
			return FileSent{}, err
		}
		if omitted, err = s.addressThread(ctx, label, in, &d); err != nil {
			return FileSent{}, err
		}
	}

	if len(files) > core.MaxFiles {
		return FileSent{}, codedErr(ErrorTooLarge, "at most %d files", core.MaxFiles)
	}
	for _, p := range files {
		if !strings.HasPrefix(p, KeptPrefix) && !filepath.IsAbs(p) {
			return FileSent{}, userErr("a file is an absolute path, or sha384:<hex> to keep one of the version replaced")
		}
	}

	if _, err := s.roomLabel(ctx, room); err != nil {
		return FileSent{}, err
	}
	res, err := s.r.files.RequestSend(ctx, FileSend{Draft: d, Replaces: in.Replaces, Files: files})
	if err != nil {
		return FileSent{}, cannotAttachErr(err, files)
	}
	sent := Sent{Room: res.Room, To: res.To, ToOmitted: omitted}
	if res.State == RequestSent && in.Replaces == "" {
		s.noteRecipients(ctx, &sent)
	}
	sent, err = s.labelled(ctx, sent, nil)
	sent.OnlyMachine = sent.OnlyMachine && res.State == RequestSent
	return FileSent{FileSendResult: res, Label: sent.Label, OnlyMachine: sent.OnlyMachine, ToOmitted: sent.ToOmitted,
		NotRegistered: sent.NotRegistered, NotSeen: sent.NotSeen, Quiet: sent.Quiet}, err
}

func cannotAttachErr(err error, files []string) error {
	paths := false
	for _, p := range files {
		paths = paths || !strings.HasPrefix(p, KeptPrefix)
	}
	var fe *store.FileError
	var ue *UserError
	var rr recordRefusal
	switch {
	case errors.As(err, &rr):
		return rr.UserError
	case !paths:
		return err
	case errors.As(err, &fe):
		slog.Debug("send with files refused", "op", fe.Op, "code", fe.Code)
	case errors.As(err, &ue):
		slog.Debug("send with files refused", "code", ue.CodeOf())
	}
	return err
}

func (s *Surface) SnapshotFile() (*os.File, error) { return s.m.st.SnapshotFile() }

// MinFetchPrefix is the fewest characters of a file's sha384 that fetch
// takes, as many as name a machine.
const MinFetchPrefix = MinMachinePrefix

const fetchHashHint = "fetch takes the sha384 on the file's line in inbox, not the message id"

// CheckFetchSHA384 reports whether sha can name a file: its whole sha384 or a
// prefix of at least MinFetchPrefix characters, which only the daemon can look up.
func CheckFetchSHA384(sha string) error {
	lower := core.IsLowerHex(sha)
	switch {
	case core.ValidSHA384(sha), lower && len(sha) >= MinFetchPrefix && len(sha) < sha384Len:
		return nil
	case len(sha) >= ShortIDLen && len(sha) <= core.IDHexLen && core.IsLowerHex(strings.ToLower(sha)):
		return userErr(fetchHashHint)
	case lower && len(sha) > 0 && len(sha) < MinFetchPrefix:
		return userErr("give at least %d characters of the file's sha384, as inbox shows it", MinFetchPrefix)
	}
	return userErr("sha384 is 96 lowercase hex, or at least its first %d: the file's sha384 as inbox shows it", MinFetchPrefix)
}

const sha384Len = 96

// An ambiguous prefix's refusal lists at most maxNamedFiles files, each by at
// least shownPrefixLen characters of its sha384.
const (
	maxNamedFiles  = 3
	shownPrefixLen = 16
)

// fileNamed answers the sha384 of the one file the agent may fetch whose
// sha384 starts with prefix. A file it was shown that is no longer offered
// counts only when no other matches, so that fetch can say what became of it.
func (s *Surface) fileNamed(ctx context.Context, agent, room, msg, prefix string) (string, error) {
	f := s.r.files
	rooms := []string{room}
	if room == "" {
		f.r.mu.Lock()
		rooms = rooms[:0]
		for id := range f.r.rooms {
			rooms = append(rooms, id)
		}
		f.r.mu.Unlock()
	}
	names := map[string]string{}
	live, gone := map[string]bool{}, map[string]bool{}
	for _, room := range rooms {
		matches := map[string]string{}
		if err := s.m.st.View(ctx, func(rd *store.Reader) error {
			sets, err := rd.FileRecords(room)
			if err != nil {
				return err
			}
			for _, set := range sets {
				items, err := rd.FileItems(room, set.Record)
				if err != nil {
					return err
				}
				for _, it := range items {
					if strings.HasPrefix(it.SHA384, prefix) {
						matches[it.SHA384] = it.Name
					}
				}
			}
			return nil
		}); err != nil {
			return "", err
		}
		for sha, name := range matches {
			var msgs []string
			if err := s.m.st.View(ctx, func(rd *store.Reader) (err error) {
				msgs, err = rd.MessagesListing(room, sha)
				return err
			}); err != nil {
				return "", err
			}
			for _, m := range msgs {
				if msg != "" && m != msg {
					continue
				}
				c, err := f.check(ctx, room, m, sha, "")
				if err != nil {
					return "", err
				}
				switch {
				case c.mf == nil:
				case c.listed && !c.isList:
					ok, err := f.shown(ctx, agent, room, c)
					if err != nil {
						return "", err
					}
					if ok {
						live[sha], names[sha] = true, name
					}
				case f.shownAny(ctx, agent, room, c):
					gone[sha], names[sha] = true, name
				}
			}
		}
	}
	found := live
	if len(found) == 0 {
		found = gone
	}
	shas := slices.Sorted(maps.Keys(found))
	switch {
	case len(shas) == 1:
		return shas[0], nil
	case len(shas) == 0:
		why := "no file shown to " + agent + " has a sha384 that starts " + prefix +
			": read its message first, and check the characters against the file's line in inbox"
		if len(prefix) >= ShortIDLen && len(prefix) <= core.IDHexLen {
			why += " (" + fetchHashHint + ")"
		}
		return "", &UserError{Code: ErrorNotShown, Msg: why}
	}
	// Whole hashes would not fit a refusal: enough of each to tell them apart.
	named := shas[:min(len(shas), maxNamedFiles)]
	n := max(len(prefix), shownPrefixLen)
	for n < sha384Len && len(slices.CompactFunc(slices.Clone(shas), func(a, b string) bool { return a[:n] == b[:n] })) < len(shas) {
		n++
	}
	var list []string
	for _, sha := range named {
		list = append(list, sha[:n]+" ("+display.Isolate(display.EscapeDisplay(names[sha]))+")")
	}
	if more := len(shas) - len(named); more > 0 {
		list = append(list, fmt.Sprintf("and %d more", more))
	}
	return "", userErr("%s starts the sha384 of %d files: give more of its characters. %s", prefix, len(shas), strings.Join(list, ", "))
}

func (s *Surface) Fetch(ctx context.Context, agent, room, sha, msg string, wait time.Duration) (FetchResult, error) {
	if s.r.files == nil {
		return FetchResult{}, errNoFiles
	}
	label, err := s.label(agent)
	if err != nil {
		return FetchResult{}, err
	}
	if room != "" {
		if room, err = s.ResolveRoom(ctx, room); err != nil {
			return FetchResult{}, err
		}
	}
	if wait < 0 || wait > time.Duration(core.MaxFetchWaitMS)*time.Millisecond {
		return FetchResult{}, userErr("wait is 0 to 120 seconds")
	}
	if err := CheckFetchSHA384(sha); err != nil {
		return FetchResult{}, err
	}
	if err := s.resolveIDs(ctx, &msg); err != nil {
		return FetchResult{}, err
	}
	if !core.ValidSHA384(sha) {
		if sha, err = s.fileNamed(ctx, label, room, msg, sha); err != nil {
			return FetchResult{}, err
		}
	}
	res, err := s.r.files.fetchWaiting(ctx, FetchOpts{Agent: label, Room: room, SHA384: sha, Message: msg, Wait: wait})
	if err == nil && (res.From != "" || len(res.Holders) > 0) {
		s.markFetchIDs(ctx, &res)
	}
	return res, err
}

func (s *Surface) markFetchIDs(ctx context.Context, res *FetchResult) {
	keys := []string{res.From}
	for _, h := range res.Holders {
		keys = append(keys, h.Node)
	}
	ids, err := s.ids(ctx, keys)
	if err != nil {
		return
	}
	if res.From != "" {
		res.FromShared = new(ids.shared[res.From])
	}
	ids.markHolders(res.Holders)
}

func (x idForms) markHolders(holders []FetchHolder) {
	for i, h := range holders {
		holders[i].IDShared = new(x.shared[h.Node])
	}
}

var fetchPoll = 2 * time.Second

func (f *Files) fetchWaiting(ctx context.Context, o FetchOpts) (FetchResult, error) {
	if o.Wait <= 0 {
		return f.Fetch(ctx, o)
	}
	wait := fetchWait{deadline: time.Now().Add(min(o.Wait, core.MaxFetchWaitMS*time.Millisecond))}
	for {
		r, err := f.fetch(ctx, o, &wait)
		left := time.Until(wait.deadline)
		if err != nil || r.State != FetchComing && r.State != FetchPartial || left <= 0 {
			return r, err
		}
		_ = f.m.hookAt("files:pending")
		select {
		case <-wait.wake:
		case <-time.After(min(fetchPoll, left)):
		case <-ctx.Done():
			return r, nil
		}

		if ctx.Err() != nil || !time.Now().Before(wait.deadline) {
			return r, nil
		}
		wait.pending = r
	}
}

type RoomFilesView struct {
	Room   string
	Mode   string
	Held   int64
	Budget int64

	Ask bool
}

func (s *Surface) RoomFiles(ctx context.Context, room, mode string) (RoomFilesView, error) {
	id, err := s.ResolveRoom(ctx, room)
	if err != nil {
		return RoomFilesView{}, err
	}
	switch mode {
	case "":
	case store.FilesOff, store.FilesCarry, store.FilesKeep:
		if s.r != nil {
			if err := s.r.setAsideErr(id); err != nil {
				return RoomFilesView{}, err
			}
		}
		if err := s.m.st.SetFileMode(ctx, id, mode, s.m.now()); err != nil {
			return RoomFilesView{}, err
		}
	default:
		return RoomFilesView{}, userErr("the files setting is off, carry or keep")
	}
	v := RoomFilesView{Room: id}
	v.Budget, _ = s.m.st.FileBudgets()
	err = s.m.st.View(ctx, func(rd *store.Reader) (err error) {
		if v.Mode, err = rd.FileMode(id); err != nil {
			return err
		}
		if v.Ask, err = rd.FilesAsk(id); err != nil {
			return err
		}
		v.Held, _, err = rd.FileUsage(id)
		return err
	})
	return v, err
}

type FilesUsage struct {
	Held   int64
	Budget int64

	Unknown int64

	UnknownBytes int64
}

func (s *Surface) filesStatus(ctx context.Context, rooms []RoomInfo) (FilesUsage, map[string]RoomFilesView, error) {
	var u FilesUsage
	rb, mb := s.m.st.FileBudgets()
	u.Budget, u.Unknown, u.UnknownBytes = mb, s.m.st.UnknownFiles(), s.m.st.UnknownBytes()
	status := make(map[string]store.RoomFileStatus, len(rooms))
	for _, r := range rooms {
		status[r.ID] = store.RoomFileStatus{}
	}
	err := s.m.st.View(ctx, func(rd *store.Reader) error {
		var err error
		u.Held, err = rd.FileStatus(status)
		return err
	})
	if err != nil {
		return FilesUsage{}, nil, err
	}
	per := make(map[string]RoomFilesView, len(status))
	for id, v := range status {
		per[id] = RoomFilesView{Room: id, Budget: rb, Mode: v.Mode, Ask: v.Ask, Held: v.Held}
	}
	return u, per, nil
}

type TraceFile struct {
	SHA384  string
	Name    string
	Size    int64
	State   string
	Holders []FetchHolder
}

func (v *roomView) traceFiles(msg string) ([]TraceFile, error) {
	rd, room := v.rd, v.room
	mf, err := rd.MessageFiles(room, msg, v.self, v.now)
	if err != nil || mf.Gone || mf.Winner == nil || !mf.Winner.Keep {
		return nil, err
	}
	var out []TraceFile
	for _, it := range mf.Winner.Items {
		tf := TraceFile{SHA384: it.SHA384, Name: it.Name, Size: it.Size, State: itemState(rd, room, msg, it.SHA384)}
		obs, err := rd.FileObs(room, msg, it.SHA384)
		if err != nil {
			return nil, err
		}
		for _, ob := range obs {
			tf.Holders = append(tf.Holders, FetchHolder{Node: ob.Peer, At: ob.At.UTC().Format(time.RFC3339), Answer: ob.Answer})
		}
		out = append(out, tf)
	}
	return out, nil
}

type SendView struct {
	Agent            string
	AgentMark        string
	To               []string
	ToMarks          []string
	Everyone         bool
	Parent           string
	ParentAuthor     string
	ParentAuthorMark string
	Members          int
	Replaces         string
	Base             string
	ReplacesLine     string
	TextLine         string

	Body  string
	Files []SendFileView
	Terms string
}

type SendFileView struct {
	Path   string
	Name   string
	Size   int64
	SHA384 string
	Type   string
	Kept   bool
	Links  int
}

func (s *Surface) describeSend(ctx context.Context, q store.Request, v *RequestView) error {
	var d store.SendDraft
	if err := json.Unmarshal([]byte(q.Draft), &d); err != nil {
		return err
	}

	if d.Secret != "" {
		v.Warning = "this waits for you because " + display.Isolate(display.EscapeDisplay(d.Secret)) + " looks as if it held a secret, such as a key or a password"
	} else if linked := hardLinkedFile(d); linked != "" {
		v.Warning = "this waits for you because " + display.Isolate(display.EscapeDisplay(linked)) + " has more than one name on disk, so its other path could not be checked"
	}
	sv := &SendView{Everyone: d.Everyone || len(d.To) == 0,
		Parent: d.Parent, Replaces: d.Replaces, Base: d.Base, TextLine: display.EscapeDisplay(firstLineOf(d.Text)),
		Body: display.EscapeDisplayLines(d.Text), Terms: q.Terms}

	sv.Members = d.Members
	var parent *core.Addressee
	_ = s.m.view(ctx, q.Room, func(rv *roomView) error {
		if d.Replaces != "" {

			h, err := rv.get(d.Replaces)
			if err != nil || h == nil {
				return err
			}
			sv.Parent = h.f.Parent
			t, _, _, err := rv.currentText(h)
			if err == nil && t != nil {
				sv.ReplacesLine = display.EscapeDisplay(firstLineOf(t.f.Text))
			}
			if err != nil {
				return err
			}
		}
		if sv.Parent != "" && len(sv.To) == 0 && !sv.Everyone {
			if p, err := rv.get(sv.Parent); err == nil && p != nil {
				parent = &core.Addressee{Agent: p.f.Agent, Node: p.author}
			}
		}
		return nil
	})

	nodes := []string{s.m.ID}
	for _, a := range d.To {
		nodes = append(nodes, a.Node)
	}
	if parent != nil {
		nodes = append(nodes, parent.Node)
	}
	x, _ := s.ids(ctx, nodes)
	sv.Agent = x.agent(d.Agent, s.m.ID)
	sv.AgentMark = AuthorMark(sv.Agent, true)
	for _, a := range d.To {
		id := x.agent(a.Agent, a.Node)
		sv.To = append(sv.To, id)
		sv.ToMarks = append(sv.ToMarks, AuthorMark(id, a.Node == s.m.ID))
	}
	if parent != nil {
		sv.ParentAuthor = x.agent(parent.Agent, parent.Node)
		sv.ParentAuthorMark = AuthorMark(sv.ParentAuthor, parent.Node == s.m.ID)
	}
	var total int64
	for _, x := range d.Files {
		f := SendFileView{Path: display.EscapeDisplay(x.Path), Name: display.EscapeDisplay(x.Name), Size: x.Size, SHA384: x.SHA384, Type: x.Type, Kept: x.Kept,
			Links: x.Links}
		if x.Kept {
			f.Path = KeptPrefix + x.SHA384
		}
		total += x.Size
		sv.Files = append(sv.Files, f)
	}
	v.Send = sv
	v.Text = sendText(sv, v.RoomLabel, q.Room, total)
	return nil
}

func sendText(sv *SendView, label, room string, total int64) string {
	files := strconv.Itoa(len(sv.Files)) + " files"
	if len(sv.Files) == 1 {
		files = "1 file"
	}

	where := "room " + display.Isolate(display.EscapeDisplay(label)) + " (" + room + ")"

	agent := func(id, mark string) string {
		out := display.Isolate(display.EscapeDisplay(id))
		if mark != "" {
			out += " (" + mark + ")"
		}
		return out
	}
	to := "everyone in " + where + " (" + strconv.Itoa(sv.Members) + " members)"
	switch {
	case len(sv.To) > 0:
		ids := make([]string, len(sv.To))
		for i, a := range sv.To {
			mark := ""
			if i < len(sv.ToMarks) {
				mark = sv.ToMarks[i]
			}
			ids[i] = agent(a, mark)
		}
		to = strings.Join(ids, ", ") + " in " + where
	case !sv.Everyone && sv.ParentAuthor != "":
		to = agent(sv.ParentAuthor, sv.ParentAuthorMark) + ", the author of message " + sv.Parent + ", in " + where
	case !sv.Everyone:
		to = "the author of message " + sv.Parent + " in " + where
	}
	if sv.Replaces != "" {
		msg := sv.Replaces
		if sv.Base != "" {
			msg += " (version " + sv.Base + ")"
		}
		return fmt.Sprintf("replace message %s, which goes to %s, by agent %s, with new text and %s (%d bytes); "+
			"the replacement has only the files listed", msg, to, agent(sv.Agent, sv.AgentMark), files, total) + linksNote(sv.Files)
	}
	return fmt.Sprintf("send a message by agent %s to %s with %s (%d bytes): the files are the bytes copied when the agent asked",
		agent(sv.Agent, sv.AgentMark), to, files, total) + linksNote(sv.Files)
}

func linksNote(fs []SendFileView) string {
	var b strings.Builder
	for i, f := range fs {
		if f.Links > 1 && !f.Kept {
			fmt.Fprintf(&b, "; file %d has %d names on disk, so it may be a file you know by another path", i+1, f.Links)
		}
	}
	return b.String()
}

func (v *roomView) requestEntries(label string, visit func(Entry)) error {
	return v.rd.UnconfirmedSends(v.room, label, func(q store.Request, d store.SendDraft) {
		e := Entry{Key: q.ID, Kind: EntryRequest, ID: q.ID, Room: q.Room, From: core.AgentID(label, v.self), FromNode: v.self,
			Created: q.DecidedAt, Request: q.ID, RequestState: RequestDeclined, RequestReason: q.Reason}
		if q.State == store.RequestApproved {
			e.RequestState, e.RequestReason, e.ID = RequestSent, "", sentID(q, d)
		} else if q.State == store.RequestFailed && q.Reason == "" {
			e.RequestReason = "failed"
		}
		visit(e)
	})
}

func (s *Surface) seenRequest(ctx context.Context, label, id string) (SeenResult, error) {
	res := SeenResult{Key: id, Reason: SeenNotShown}
	q, err := s.m.st.GetRequest(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return res, nil
	}
	if err != nil {
		return res, err
	}
	var d store.SendDraft
	if q.Kind != store.RequestSendFiles || q.State == store.RequestPending ||
		json.Unmarshal([]byte(q.Draft), &d) != nil || d.Agent != label {
		return res, nil
	}
	if err := s.m.st.Show(ctx, label, q.Room, []store.Shown{{Key: store.RequestMarkKey(id), Msg: id}}); err != nil {
		return res, err
	}
	return SeenResult{Key: id, Confirmed: true}, nil
}
