package node

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/wallter/a2p2/internal/display"
	"log/slog"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

type FileSend struct {
	Draft
	Replaces string
	Files    []string
}

type FileSendResult struct {
	Request  string            `json:"request"`
	State    string            `json:"state"`
	Room     string            `json:"room"`
	To       []core.Addressee  `json:"to,omitempty"`
	Replaces string            `json:"replaces,omitempty"`
	Files    []core.FileRef    `json:"files"`
	Message  string            `json:"message,omitempty"`
	Draft    store.SendDraft   `json:"-"`
	Terms    string            `json:"-"`
	Paths    map[string]string `json:"-"`
}

const KeptPrefix = "sha384:"

func badFile(msg string) error { return &UserError{Code: ErrorInvalid, Msg: msg} }

type fileRefusal struct {
	*UserError
	cause error
}

func (r fileRefusal) Unwrap() []error { return []error{r.UserError, r.cause} }

func badFileFrom(msg string, cause error) error {
	return fileRefusal{UserError: &UserError{Code: ErrorInvalid, Msg: msg}, cause: cause}
}

func attachWords(path string, fe error) string {
	var xfe *store.FileError
	if errors.As(fe, &xfe) {
		return errorf("cannot attach %s: %s", display.EscapeDisplay(path), attachReason(xfe))
	}
	return errorf("cannot attach %s: it could not be opened or read", display.EscapeDisplay(path))
}

func attachReason(fe *store.FileError) string {
	switch fe.Code {
	case "not_found":
		return "there is no such file"
	case "permission":
		return "no permission to read it"
	case "not_regular":
		return "it is not a regular file"
	case "home":
		return "it is one of a2p2's own files"
	case "remote_or_device":
		return "it is a device or system path"
	case "links":
		return "it has too many symbolic links"
	case "changed":
		return "it changed while it was being opened"
	case "empty":
		return "it is empty"
	}
	return "it could not be opened or read"
}

func noSpaceErr(err error) error {
	var e *store.NoSpaceError
	if !errors.As(err, &e) {
		return &UserError{Code: ErrorInvalid, Msg: "the space for files is used up"}
	}
	where, used, budget := "this room", e.RoomUsed, e.RoomBudget
	if e.RoomUsed+e.Need <= e.RoomBudget {
		where, used, budget = "this machine", e.MachineUsed, e.MachineBudget
	}
	return &UserError{Code: ErrorInvalid, Msg: fmt.Sprintf("not enough space for files: these need %s, and %s has %s free of %s",
		sizeWords(e.Need), where, sizeWords(max(budget-used, 0)), sizeWords(budget))}
}

func sizeWords(n int64) string {
	return display.FormatBytes(n)
}

func (f *Files) RequestSend(ctx context.Context, s FileSend) (FileSendResult, error) {
	var res FileSendResult
	if err := checkAgent(s.Agent); err != nil {
		return res, err
	}
	if len(s.Files) > core.MaxFiles {
		return res, &UserError{Code: ErrorTooLarge, Msg: "at most " + strconv.Itoa(core.MaxFiles) + " files"}
	}
	if len(s.Files) == 0 {
		return res, badFile("a send with files names at least one file; a replacement without files is a plain replace")
	}
	if s.Everyone && len(s.To) > 0 {
		return res, userErr("a post to everyone names no addressees")
	}
	if s.Replaces != "" && (s.ReplyTo != "" || len(s.To) > 0 || s.Everyone || s.AskHandled || len(s.Choices) > 0) {
		return res, userErr("a replacement takes only text and files")
	}
	if len(s.Choices) > 0 {
		return res, userErr("a send with files carries no choices")
	}
	if err := f.r.setAsideErr(s.Room); err != nil {
		return res, err
	}
	if _, err := f.r.State(s.Room); err != nil {
		return res, err
	}
	now := f.m.now()
	d := store.SendDraft{Agent: s.Agent, Text: s.Text, To: s.To, Everyone: s.Everyone, Parent: s.ReplyTo,
		AskHandled: s.AskHandled, Replaces: s.Replaces}
	if d.Parent != "" && len(d.To) == 0 && !d.Everyone {

		if err := f.m.view(ctx, s.Room, func(v *roomView) error {
			p, err := v.get(d.Parent)
			if err != nil {
				return err
			}
			if p == nil || p.f.Kind != core.KindMessage {
				return ErrNotHeld
			}
			d.To = []core.Addressee{{Node: p.author, Agent: p.f.Agent}}
			return nil
		}); err != nil {
			return res, err
		}
	}
	var mf *store.MessageFiles
	if s.Replaces != "" {
		if !validRecordID(s.Replaces) {
			return res, badFile("replaces is a message id")
		}
		if err := f.m.st.View(ctx, func(rd *store.Reader) (err error) {
			mf, err = rd.MessageFiles(s.Room, s.Replaces, f.m.ID, now)
			return err
		}); err != nil {
			return res, err
		}
		if mf.Author != f.m.ID || mf.Gone || mf.Winner == nil {
			return res, ErrNotAllowed
		}
		d.Base = mf.Winner.ID

		if err := f.m.view(ctx, s.Room, func(v *roomView) (err error) {
			d.To, err = replacedAudience(v, s.Replaces)
			return err
		}); err != nil {
			return res, err
		}
	}

	for _, p := range s.Files {
		if strings.HasPrefix(p, KeptPrefix) {
			sha := strings.TrimPrefix(p, KeptPrefix)
			if mf == nil || !core.ValidSHA384(sha) {
				return res, badFile("sha384:<hex> keeps a file of the version replaced")
			}
			if _, isList, ok := mf.Listed(sha); !ok || isList {
				return res, badFile("the version replaced does not list " + sha)
			}
		} else if !filepath.IsAbs(p) {
			return res, badFile("a file is an absolute path")
		}
	}

	d.Everyone = len(d.To) == 0
	if d.Everyone {

		if err := f.m.st.View(ctx, func(rd *store.Reader) (err error) {
			d.Members, d.MemberSet, err = memberSet(rd, s.Room)
			return err
		}); err != nil {
			return res, err
		}
	}

	var replied string
	if err := f.m.checkWrite(ctx, s.Room, d.Agent, f.publishDecide(s.Room, d, placeholderSHA(0), &replied)); err != nil {
		return res, unwritable(err)
	}
	if d.Replaces == "" {
		// The draft records the version it answers, so that a later confirm
		// settles that text and not one the sender never saw.
		d.Base = replied
	}

	paths := false
	for _, p := range s.Files {
		paths = paths || !strings.HasPrefix(p, KeptPrefix)
	}
	switch full, err := f.m.st.PendingFull(ctx, s.Room, MaxPendingRequests, f.m.now()); {
	case err != nil:
		return res, err
	case full:
		return res, &UserError{Code: ErrorRateLimited, Msg: store.ErrTooManyPending.Error()}
	}

	select {
	case f.staging <- struct{}{}:
		defer func() { <-f.staging }()
	case <-ctx.Done():
		return res, ctx.Err()
	}
	id := f.r.newID()
	seen := map[string]bool{}
	staged := []store.StagedFile{}

	srcs := map[int]*store.Source{}
	defer func() {
		for _, src := range srcs {
			src.Close()
		}
	}()
	fail := func(err error) (FileSendResult, error) {
		f.m.st.DropStaging(id)
		f.m.st.ReleaseStaging(id)
		return FileSendResult{}, err
	}

	sizes := map[int]int64{}
	var total int64
	var refusal error
	for i, p := range s.Files {
		if strings.HasPrefix(p, KeptPrefix) {
			continue
		}
		_ = f.m.hookAt("files:open")
		src, err := f.m.st.OpenSource(p)
		if err != nil {
			if refusal == nil {
				fe := store.FileErrorOf("open", err)
				refusal = badFileFrom(attachWords(p, fe), fe)
			}
			continue
		}
		srcs[i] = src
		if src.Size > core.MaxFileSize {
			if refusal == nil {
				refusal = &UserError{Code: ErrorInvalid,
					Msg: errorf("cannot attach %s: it is larger than the limit of %s", display.EscapeDisplay(p), sizeWords(core.MaxFileSize))}
			}
			continue
		}
		if src.Size == 0 && refusal == nil {
			refusal = &UserError{Code: ErrorInvalid, Msg: errorf("cannot attach %s: it is empty", display.EscapeDisplay(p))}
		}
		sizes[i] = src.Size
		total += src.Size
	}

	pre := store.SendDraft{}
	for i, p := range s.Files {
		name := filepath.Base(p)
		if src := srcs[i]; src != nil {
			name = filepath.Base(src.Path)
		}
		if !core.ValidFileName(name) {
			name = store.SafeName(name)
		}
		x := store.DraftFile{StagedFile: store.StagedFile{N: i, SHA384: placeholderSHA(i + 1), Size: sizes[i]}, Name: name}
		if strings.HasPrefix(p, KeptPrefix) {
			var ref core.FileRef
			var isList, ok bool
			if mf != nil {
				ref, isList, ok = mf.Listed(strings.TrimPrefix(p, KeptPrefix))
			}
			if !ok || isList {
				continue
			}
			x.Name, x.Size, x.Type = ref.Name, ref.Size, ref.Type
		}
		pre.Files = append(pre.Files, x)
	}
	if _, err := core.EncodeManifest(draftManifest(pre, strings.Repeat("00", 16))); err != nil && refusal == nil {
		refusal = badFile("the files break a manifest rule: " + err.Error())
	}
	_ = f.m.hookAt("files:reserve")
	switch err := f.m.st.ReserveStaging(ctx, s.Room, id, total); {
	case refusal != nil:
		if err == nil {
			f.m.st.ReleaseStaging(id)
		}
		return res, refusal
	case errors.Is(err, store.ErrNoSpace):
		return res, noSpaceErr(err)
	case err != nil:
		return res, err
	}
	for i, p := range s.Files {
		var df store.DraftFile
		if strings.HasPrefix(p, KeptPrefix) {
			sha := strings.TrimPrefix(p, KeptPrefix)
			if mf == nil || !core.ValidSHA384(sha) {
				return fail(badFile("sha384:<hex> keeps a file of the version replaced"))
			}
			ref, isList, ok := mf.Listed(sha)
			if !ok || isList {
				return fail(badFile("the version replaced does not list " + sha))
			}
			df = store.DraftFile{StagedFile: store.StagedFile{N: i, SHA384: sha, Size: ref.Size, Kept: true}, Name: ref.Name, Type: ref.Type}
		} else {
			if !filepath.IsAbs(p) {
				return fail(badFile("a file is an absolute path"))
			}
			sf, err := f.m.st.StageSource(id, i, srcs[i], sizes[i])
			switch {
			case errors.Is(err, store.ErrTooLarge):
				return fail(&UserError{Code: ErrorInvalid,
					Msg: errorf("cannot attach %s: it grew while it was staged; ask again", display.EscapeDisplay(p))})
			case err != nil:
				fe := store.FileErrorOf("read", err)
				return fail(badFileFrom(attachWords(p, fe), fe))
			}
			name := filepath.Base(sf.Path)
			if !core.ValidFileName(name) {
				name = store.SafeName(name)
			}
			df = store.DraftFile{StagedFile: store.StagedFile{N: i, SHA384: sf.SHA384, Size: sf.Size}, Path: sf.Path, Name: name,
				Links: sf.Links}
			if sec := f.secretOf(id, i, p, sf.Path); sec != "" {
				addSecretName(&d.Secret, sec)
			}
		}
		if seen[df.SHA384] {

			if !df.Kept {
				if err := f.m.st.DropStaged(id, i); err != nil {

					return fail(badFileFrom("a staged file could not be removed", err))
				}
			}
			continue
		}
		seen[df.SHA384] = true
		d.Files = append(d.Files, df)
		staged = append(staged, df.StagedFile)
	}
	_ = f.m.hookAt("files:staged")
	if _, err := core.EncodeManifest(draftManifest(d, strings.Repeat("00", 16))); err != nil {
		return fail(badFile("the files break a manifest rule: " + err.Error()))
	}
	draft, err := json.Marshal(d)
	if err != nil {
		return fail(err)
	}
	q := store.Request{ID: id, Kind: store.RequestSendFiles, Room: s.Room, Created: now, State: store.RequestPending,
		Draft: string(draft), Terms: SendTerms(s.Room, d)}
	switch err := f.m.st.CreateSendRequest(ctx, q, staged, MaxPendingRequests); {
	case errors.Is(err, store.ErrNoSpace):
		return fail(noSpaceErr(err))
	case errors.Is(err, store.ErrTooManyPending) && paths:

		return fail(badFileFrom("the room's requests filled while the files were staged", errFilledMeanwhile))
	case errors.Is(err, store.ErrTooManyPending):
		return fail(&UserError{Code: ErrorRateLimited, Msg: err.Error()})
	case err != nil:
		return fail(err)
	}

	var to []core.Addressee
	if !d.Everyone {
		to = d.To
	}
	res = FileSendResult{Request: id, State: "waiting", Room: s.Room, To: to, Replaces: s.Replaces, Draft: d, Terms: q.Terms}
	for _, x := range d.Files {
		res.Files = append(res.Files, core.FileRef{Name: x.Name, Size: x.Size, SHA384: x.SHA384, Type: x.Type})
	}

	if msg, err := f.sendAlone(ctx, q, d); err == nil {
		res.State, res.Message = RequestSent, msg
		return res, nil
	} else {
		slog.Info("a send with files waits for the person", "request", q.ID, "why", err)
	}

	if q, err = f.m.st.GetRequest(ctx, q.ID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			err = ErrNotAllowed
		}
		return res, err
	}
	switch q.State {
	case store.RequestPending:
	case store.RequestApproved:
		res.State, res.Message = RequestSent, sentID(q, d)
	default:
		res.State = RequestDeclined
	}
	return res, nil
}

func draftManifest(d store.SendDraft, salt string) core.Manifest {
	m := core.Manifest{Salt: salt}
	for _, x := range d.Files {
		m.Files = append(m.Files, core.FileRef{Name: x.Name, Size: x.Size, SHA384: x.SHA384, Type: x.Type})
	}
	return m
}

func replacedAudience(v *roomView, ref string) ([]core.Addressee, error) {
	t, err := v.get(ref)
	if err != nil {
		return nil, err
	}
	if t == nil || t.f.Kind != core.KindMessage {
		return nil, ErrNotAllowed
	}
	return slices.Clone(t.f.To), nil
}

func memberSet(rd *store.Reader, room string) (int, string, error) {
	ms, err := rd.RoomMembers(room)
	if err != nil {
		return 0, "", err
	}
	var keys []string
	for _, m := range ms {
		if m.Member {
			keys = append(keys, m.Node)
		}
	}
	slices.Sort(keys)
	h := sha512.New384()
	h.Write([]byte("a2p2 members 1\n"))
	for _, k := range keys {
		h.Write([]byte(k + "\n"))
	}
	return len(keys), hex.EncodeToString(h.Sum(nil)), nil
}

func SendTerms(room string, d store.SendDraft) string {
	h := sha512.New384()
	put := func(s string) { h.Write([]byte(strconv.Itoa(len(s)) + ":" + s + "\n")) }
	put("a2p2 send files 3")
	put(room)
	put(d.Agent)
	if d.Everyone || len(d.To) == 0 {
		put("everyone")
		put(strconv.Itoa(d.Members))
		put(d.MemberSet)
	}
	for _, a := range d.To {
		put(a.Node + "/" + a.Agent)
	}
	put(d.Parent)
	put(d.Replaces)
	put(d.Base)
	put(core.SHA384Hex([]byte(d.Text)))
	for _, x := range d.Files {
		path := x.Path
		if x.Kept {
			path = KeptPrefix + x.SHA384
		}
		put(path)
		put(strconv.FormatInt(x.Size, 10))
		put(x.SHA384)
	}
	return hex.EncodeToString(h.Sum(nil))
}

var errSendNeedsTerms = &UserError{Code: ErrorTermsChanged, Msg: "the terms shown are not the request's; show it again"}

func (f *Files) ApproveSend(ctx context.Context, id, terms string) (Confirmation, error) {
	q, err := f.m.st.GetRequest(ctx, id)
	if err != nil {
		return Confirmation{}, err
	}
	if q.Kind != store.RequestSendFiles {
		return Confirmation{}, &UserError{Code: ErrorTermsChanged, Msg: "not a send with files"}
	}
	return f.approveSend(ctx, q, terms, nil)
}

func (f *Files) approveSend(ctx context.Context, q store.Request, terms string, shown func() error) (Confirmation, error) {
	if q.State == store.RequestPending && (terms == "" || terms != q.Terms) {
		return Confirmation{}, errSendNeedsTerms
	}
	return f.confirmSend(ctx, q, sendApproval{yes: true, shown: shown})
}

type sendApproval struct {
	yes bool

	shown func() error

	alone string
}

var errShownChanged = &UserError{Msg: RequestChangedText}

func (f *Files) confirmSend(ctx context.Context, q store.Request, how sendApproval) (Confirmation, error) {
	now := f.m.now()
	if q.State == store.RequestFailed || q.State == store.RequestDeclined {
		return Confirmation{ID: q.ID, State: q.State, Reason: q.Reason}, nil
	}
	if q.State != store.RequestPending {
		return Confirmation{}, &UserError{errNotPendingText, ErrorAlreadyDone}
	}
	decide := func(state, reason string) (Confirmation, error) {
		if how.alone != "" {
			return Confirmation{}, fmt.Errorf("%w: %s", errLeftToPerson, reason)
		}
		if err := f.m.st.DecideSend(ctx, q.ID, state, reason, now); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return Confirmation{}, &UserError{errNotPendingText, ErrorAlreadyDone}
			}
			return Confirmation{}, err
		}

		f.m.wakes.touch(q.Room)
		return Confirmation{ID: q.ID, State: state, Reason: reason}, nil
	}
	if !q.Created.IsZero() && !now.Before(q.Created.Add(core.StagingLife)) {
		if how.shown != nil {
			if err := how.shown(); err != nil {
				return Confirmation{}, err
			}
		}
		return decide(store.RequestDeclined, store.ReasonSendExpired)
	}
	if !how.yes {
		return decide(store.RequestDeclined, "")
	}
	var d store.SendDraft
	if err := json.Unmarshal([]byte(q.Draft), &d); err != nil || SendTerms(q.Room, d) != q.Terms {
		return decide(store.RequestFailed, "the request's terms do not match what was staged")
	}
	for _, x := range d.Files {
		if !x.Kept && f.m.st.CheckStaged(q.ID, x.N, x.SHA384, x.Size) != nil {
			return decide(store.RequestFailed, store.ReasonSendChanged)
		}

		if !x.Kept && f.m.st.StagedHomeFile(x.Path, x.SHA384) {
			return decide(store.RequestFailed, store.ReasonSendHomeFile)
		}
	}
	if d.Replaces != "" {
		var ok bool
		if err := f.m.st.View(ctx, func(rd *store.Reader) (err error) {
			ok, err = store.StillReplaceable(rd, q.Room, f.m.ID, d, now)
			return err
		}); err != nil {
			return Confirmation{}, err
		}
		if !ok {
			return decide(store.RequestFailed, store.ReasonSendReplaced)
		}
	}
	sf := store.SendFiles{Request: q.ID, Room: q.Room, Clock: f.m.now, Alone: how.alone}
	var rnd [16]byte
	f.m.rand(rnd[:])
	salt, err := core.NewSalt(rnd[:])
	if err != nil {
		return Confirmation{}, err
	}
	man := draftManifest(d, salt)
	if sf.Manifest, err = core.EncodeManifest(man); err != nil {
		return decide(store.RequestFailed, "the files break a manifest rule")
	}
	for _, x := range d.Files {
		sf.Files = append(sf.Files, x.StagedFile)
	}
	decideAll := f.publishDecide(q.Room, d, core.SHA384Hex(sf.Manifest), new(string))
	if how.shown != nil {
		publish := decideAll
		decideAll = func(v *roomView, rf *core.RecordFields) error {
			if err := how.shown(); err != nil {
				return err
			}
			return publish(v, rf)
		}
	}
	if how.alone != "" {
		publish := decideAll
		decideAll = func(v *roomView, rf *core.RecordFields) error {
			if err := asksFirst(v, q.Room); err != nil {
				return err
			}
			return publish(v, rf)
		}
	}

	switch err := f.m.checkWrite(ctx, q.Room, d.Agent, decideAll); {
	case errors.Is(err, errShownChanged):
		return Confirmation{}, err
	case errors.Is(err, errReplacedMeanwhile):
		return decide(store.RequestFailed, store.ReasonSendReplaced)
	case errors.Is(err, errTermsChangedMeanwhile):
		return decide(store.RequestFailed, ErrorTermsChanged)
	case err != nil:
		var ue *UserError
		if errors.As(err, &ue) {
			return decide(store.RequestFailed, ReasonSendUnwritable)
		}
		return Confirmation{}, err
	}
	sent, err := f.m.writeWith(ctx, q.Room, d.Agent, decideAll, func(ctx context.Context, now time.Time,
		build func(*store.Reader) (*core.VerifiedRecord, error)) (*core.VerifiedRecord, error) {

		if err := f.m.hookAt("files:publish"); err != nil {
			return nil, err
		}
		return f.m.st.WriteWithFiles(ctx, now, sf, man, build)
	})
	switch {
	case errors.Is(err, errShownChanged):
		return Confirmation{}, err
	case errors.Is(err, errReplacedMeanwhile):
		return decide(store.RequestFailed, store.ReasonSendReplaced)
	case errors.Is(err, errTermsChangedMeanwhile):
		return decide(store.RequestFailed, ErrorTermsChanged)
	case errors.Is(err, store.ErrSendExpired):
		return decide(store.RequestDeclined, store.ReasonSendExpired)
	case errors.Is(err, store.ErrStagingChanged):
		return decide(store.RequestFailed, store.ReasonSendChanged)
	case err != nil:
		return Confirmation{}, err
	}
	f.sweepRoom(ctx, q.Room)
	return Confirmation{ID: q.ID, State: store.RequestApproved, Entry: sent.ID, Effect: sent.ID, Entries: []string{sent.ID}}, nil
}

// publishDecide writes the draft's record. replied gets the version of the
// message it replies to, if any.
func (f *Files) publishDecide(room string, d store.SendDraft, msha string, replied *string) func(*roomView, *core.RecordFields) error {
	var fields func(*roomView, *core.RecordFields) error
	if d.Replaces != "" {
		fields = amendDecide(f.m.ID, d.Replaces, core.KindReplace, d.Text)
	} else {
		var to []core.Addressee
		fields = sendDecide(Draft{Room: room, Agent: d.Agent, Text: d.Text, To: d.To, Everyone: d.Everyone,
			ReplyTo: d.Parent, AskHandled: d.AskHandled}, &to, replied)
	}
	return func(v *roomView, rf *core.RecordFields) error {
		if err := fields(v, rf); err != nil {
			return err
		}
		if d.Everyone || len(d.To) == 0 {
			n, set, err := memberSet(v.rd, room)
			if err != nil {
				return err
			}
			if n != d.Members || set != d.MemberSet {
				return errTermsChangedMeanwhile
			}
		}
		if d.Replaces != "" {
			to, err := replacedAudience(v, d.Replaces)
			if err != nil {
				return err
			}
			if !slices.Equal(to, d.To) {
				return errTermsChangedMeanwhile
			}
			_ = f.m.hookAt("files:replaceable")
			ok, err := store.StillReplaceable(v.rd, room, f.m.ID, d, f.m.now())
			if err != nil {
				return err
			}
			if !ok {
				return errReplacedMeanwhile
			}
		}
		rf.Files = msha
		return nil
	}
}

const ReasonSendUnwritable = "the message cannot be written: its text or recipients break a limit of a record"

func placeholderSHA(i int) string { return fmt.Sprintf("%096x", i) }

func unwritable(err error) error {
	switch {
	case errors.Is(err, errTermsChangedMeanwhile):
		return &UserError{Code: ErrorTermsChanged, Msg: "the room's members changed while the send was asked; ask again"}
	case errors.Is(err, errReplacedMeanwhile):
		return ErrNotAllowed
	}
	var ue *UserError
	if errors.As(err, &ue) {
		return recordRefusal{ue}
	}
	return err
}

type recordRefusal struct{ *UserError }

func (r recordRefusal) Unwrap() error { return r.UserError }

var errReplacedMeanwhile = errors.New("files: the replaced version changed before approval")

var errFilledMeanwhile = &store.FileError{Op: "request", Code: "queue_full"}

var errTermsChangedMeanwhile = errors.New("files: the recipients changed before publication")
