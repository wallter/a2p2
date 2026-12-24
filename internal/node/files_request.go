package node

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/store"
)

// RequestSend checks a send with files, stages them and records the request.
// It is sent at once when the room lets agents send files alone; otherwise it
// waits for the person.
func (f *Files) RequestSend(ctx context.Context, s FileSend) (FileSendResult, error) {
	s.asked = f.m.now()
	d, prior, err := f.checkSend(ctx, s)
	if err != nil {
		return FileSendResult{}, err
	}
	q, err := f.stageSend(ctx, s, prior, &d)
	if err != nil {
		return FileSendResult{}, err
	}
	return f.settleSend(ctx, q, d)
}

func (s FileSend) check() error {
	if err := checkAgent(s.Agent); err != nil {
		return err
	}
	switch {
	case len(s.Files) > core.MaxFiles:
		return &UserError{Code: ErrorTooLarge, Msg: "at most " + strconv.Itoa(core.MaxFiles) + " files"}
	case len(s.Files) == 0:
		return badFile("a send with files names at least one file; a replacement without files is a plain replace")
	case s.Everyone && len(s.To) > 0:
		return userErr("a post to everyone names no addressees")
	case s.Replaces != "" && (s.ReplyTo != "" || len(s.To) > 0 || s.Everyone || s.AskHandled || len(s.Choices) > 0):
		return userErr("a replacement takes only text and files")
	case len(s.Choices) > 0:
		return userErr("a send with files carries no choices")
	}
	return nil
}

// attaches reports whether any file comes from a path, and not from the
// version replaced.
func attaches(files []string) bool {
	return slices.ContainsFunc(files, func(p string) bool { return !strings.HasPrefix(p, KeptPrefix) })
}

// checkSend refuses what cannot be sent before any file is opened. It returns
// the draft without its files, and the files of the version replaced.
func (f *Files) checkSend(ctx context.Context, s FileSend) (store.SendDraft, *store.MessageFiles, error) {
	d := store.SendDraft{Agent: s.Agent, Text: s.Text, To: s.To, Everyone: s.Everyone, Parent: s.ReplyTo,
		AskHandled: s.AskHandled, Replaces: s.Replaces}
	if err := s.check(); err != nil {
		return d, nil, err
	}
	if err := f.r.setAsideErr(s.Room); err != nil {
		return d, nil, err
	}
	if _, err := f.r.State(s.Room); err != nil {
		return d, nil, err
	}
	prior, err := f.sendAudience(ctx, s, &d)
	if err != nil {
		return d, nil, err
	}
	for _, p := range s.Files {
		if !strings.HasPrefix(p, KeptPrefix) {
			if !filepath.IsAbs(p) {
				return d, nil, badFile("a file is an absolute path")
			}
		} else if _, err := keptFile(prior, p); err != nil {
			return d, nil, err
		}
	}
	d.Everyone = len(d.To) == 0
	if d.Everyone {
		if err := f.m.st.View(ctx, func(rd *store.Reader) (err error) {
			d.Members, d.MemberSet, err = memberSet(rd, s.Room)
			return err
		}); err != nil {
			return d, nil, err
		}
	}
	var replied string
	if err := f.m.checkWrite(ctx, s.Room, d.Agent, f.publishDecide(s.Room, d, placeholderSHA(0), &replied)); err != nil {
		return d, nil, unwritable(err)
	}
	if d.Replaces == "" {
		// The draft records the version it answers, so that a later confirm
		// settles that text and not one the sender never saw.
		d.Base = replied
	}
	full, err := f.m.st.PendingFull(ctx, s.Room, MaxPendingRequests, f.m.now())
	if err == nil && full {
		err = &UserError{Code: ErrorRateLimited, Msg: store.ErrTooManyPending.Error()}
	}
	return d, prior, err
}

// sendAudience completes the addressees of the draft: the author of a parent
// when none is named, or those of the version replaced, whose files it returns.
func (f *Files) sendAudience(ctx context.Context, s FileSend, d *store.SendDraft) (*store.MessageFiles, error) {
	if d.Parent != "" && len(d.To) == 0 && !d.Everyone {
		err := f.m.view(ctx, s.Room, func(v *roomView) error {
			p, err := v.get(d.Parent)
			if err != nil {
				return err
			}
			if p == nil || p.f.Kind != core.KindMessage {
				return ErrNotHeld
			}
			d.To = []core.Addressee{{Node: p.author, Agent: p.f.Agent}}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	if s.Replaces == "" {
		return nil, nil
	}
	if !validRecordID(s.Replaces) {
		return nil, badFile("replaces is a message id")
	}
	var mf *store.MessageFiles
	if err := f.m.st.View(ctx, func(rd *store.Reader) (err error) {
		mf, err = rd.MessageFiles(s.Room, s.Replaces, f.m.ID, s.asked)
		return err
	}); err != nil {
		return nil, err
	}
	if mf.Author != f.m.ID || mf.Gone || mf.Winner == nil {
		return nil, ErrNotAllowed
	}
	d.Base = mf.Winner.ID
	return mf, f.m.view(ctx, s.Room, func(v *roomView) (err error) {
		d.To, err = replacedAudience(v, s.Replaces)
		return err
	})
}

// keptFile is the file of the version replaced that sha384:HEX keeps.
func keptFile(prior *store.MessageFiles, given string) (core.FileRef, error) {
	sha := strings.TrimPrefix(given, KeptPrefix)
	if prior == nil || !core.ValidSHA384(sha) {
		return core.FileRef{}, badFile("sha384:<hex> keeps a file of the version replaced")
	}
	ref, isList, ok := prior.Listed(sha)
	if !ok || isList {
		return core.FileRef{}, badFile("the version replaced does not list " + sha)
	}
	ref.SHA384 = sha
	return ref, nil
}

// sendSources are the opened files of one send, by their place in it.
type sendSources struct {
	src     map[int]*store.Source
	size    map[int]int64
	total   int64
	refusal error // the first file that cannot be attached
}

func (o *sendSources) close() {
	for _, src := range o.src {
		src.Close()
	}
}

func (o *sendSources) refuse(err error) {
	if o.refusal == nil {
		o.refusal = err
	}
}

func (f *Files) openSources(files []string) *sendSources {
	o := &sendSources{src: map[int]*store.Source{}, size: map[int]int64{}}
	for i, p := range files {
		if strings.HasPrefix(p, KeptPrefix) {
			continue
		}
		_ = f.m.hookAt("files:open")
		src, err := f.m.st.OpenSource(p)
		if err != nil {
			fe := store.FileErrorOf("open", err)
			o.refuse(badFileFrom(attachWords(p, fe), fe))
			continue
		}
		o.src[i] = src
		if src.Size > core.MaxFileSize {
			o.refuse(&UserError{Code: ErrorInvalid,
				Msg: errorf("cannot attach %s: it is larger than the limit of %s", display.EscapeDisplay(p), sizeWords(core.MaxFileSize))})
			continue
		}
		if src.Size == 0 {
			o.refuse(&UserError{Code: ErrorInvalid, Msg: errorf("cannot attach %s: it is empty", display.EscapeDisplay(p))})
		}
		o.size[i] = src.Size
		o.total += src.Size
	}
	return o
}

func attachedName(path string) string {
	name := filepath.Base(path)
	if !core.ValidFileName(name) {
		name = store.SafeName(name)
	}
	return name
}

// checkManifest refuses a list of files that no manifest can hold, before
// anything is copied. The hashes are not known yet.
func (o *sendSources) checkManifest(files []string, prior *store.MessageFiles) {
	pre := store.SendDraft{}
	for i, p := range files {
		x := store.DraftFile{StagedFile: store.StagedFile{N: i, SHA384: placeholderSHA(i + 1), Size: o.size[i]}}
		if strings.HasPrefix(p, KeptPrefix) {
			ref, err := keptFile(prior, p)
			if err != nil {
				continue
			}
			x.Name, x.Size, x.Type = ref.Name, ref.Size, ref.Type
		} else if src := o.src[i]; src != nil {
			x.Name = attachedName(src.Path)
		} else {
			x.Name = attachedName(p)
		}
		pre.Files = append(pre.Files, x)
	}
	if _, err := core.EncodeManifest(draftManifest(pre, strings.Repeat("00", 16))); err != nil {
		o.refuse(badFile("the files break a manifest rule: " + err.Error()))
	}
}

// stageSend copies the files, adds them to the draft and records the request.
// What it staged is dropped again if it fails.
func (f *Files) stageSend(ctx context.Context, s FileSend, prior *store.MessageFiles, d *store.SendDraft) (store.Request, error) {
	select {
	case f.staging <- struct{}{}:
		defer func() { <-f.staging }()
	case <-ctx.Done():
		return store.Request{}, ctx.Err()
	}
	o := f.openSources(s.Files)
	defer o.close()
	o.checkManifest(s.Files, prior)
	id := f.r.newID()
	_ = f.m.hookAt("files:reserve")
	switch err := f.m.st.ReserveStaging(ctx, s.Room, id, o.total); {
	case o.refusal != nil:
		if err == nil {
			f.m.st.ReleaseStaging(id)
		}
		return store.Request{}, o.refusal
	case errors.Is(err, store.ErrNoSpace):
		return store.Request{}, noSpaceErr(err)
	case err != nil:
		return store.Request{}, err
	}
	q, err := f.stageReserved(ctx, s, id, prior, o, d)
	if err != nil {
		f.m.st.DropStaging(id)
		f.m.st.ReleaseStaging(id)
	}
	return q, err
}

func (f *Files) stageReserved(ctx context.Context, s FileSend, id string, prior *store.MessageFiles, o *sendSources, d *store.SendDraft) (store.Request, error) {
	seen := map[string]bool{}
	staged := []store.StagedFile{}
	for i, p := range s.Files {
		df, err := f.stageOne(id, i, p, prior, o, d)
		if err != nil {
			return store.Request{}, err
		}
		if seen[df.SHA384] {
			if !df.Kept {
				if err := f.m.st.DropStaged(id, i); err != nil {
					return store.Request{}, badFileFrom("a staged file could not be removed", err)
				}
			}
			continue
		}
		seen[df.SHA384] = true
		d.Files = append(d.Files, df)
		staged = append(staged, df.StagedFile)
	}
	_ = f.m.hookAt("files:staged")
	if _, err := core.EncodeManifest(draftManifest(*d, strings.Repeat("00", 16))); err != nil {
		return store.Request{}, badFile("the files break a manifest rule: " + err.Error())
	}
	draft, err := json.Marshal(d)
	if err != nil {
		return store.Request{}, err
	}
	q := store.Request{ID: id, Kind: store.RequestSendFiles, Room: s.Room, Created: s.asked, State: store.RequestPending,
		Draft: string(draft), Terms: SendTerms(s.Room, *d)}
	switch err := f.m.st.CreateSendRequest(ctx, q, staged, MaxPendingRequests); {
	case errors.Is(err, store.ErrNoSpace):
		return q, noSpaceErr(err)
	case errors.Is(err, store.ErrTooManyPending) && attaches(s.Files):
		return q, badFileFrom("the room's requests filled while the files were staged", errFilledMeanwhile)
	case errors.Is(err, store.ErrTooManyPending):
		return q, &UserError{Code: ErrorRateLimited, Msg: err.Error()}
	default:
		return q, err
	}
}

func (f *Files) stageOne(id string, i int, given string, prior *store.MessageFiles, o *sendSources, d *store.SendDraft) (store.DraftFile, error) {
	if strings.HasPrefix(given, KeptPrefix) {
		ref, err := keptFile(prior, given)
		return store.DraftFile{StagedFile: store.StagedFile{N: i, SHA384: ref.SHA384, Size: ref.Size, Kept: true}, Name: ref.Name, Type: ref.Type}, err
	}
	sf, err := f.m.st.StageSource(id, i, o.src[i], o.size[i])
	switch {
	case errors.Is(err, store.ErrTooLarge):
		return store.DraftFile{}, &UserError{Code: ErrorInvalid,
			Msg: errorf("cannot attach %s: it grew while it was staged; ask again", display.EscapeDisplay(given))}
	case err != nil:
		fe := store.FileErrorOf("read", err)
		return store.DraftFile{}, badFileFrom(attachWords(given, fe), fe)
	}
	if sec := f.secretOf(id, i, given, sf.Path); sec != "" {
		addSecretName(&d.Secret, sec)
	}
	return store.DraftFile{StagedFile: store.StagedFile{N: i, SHA384: sf.SHA384, Size: sf.Size}, Path: sf.Path,
		Name: attachedName(sf.Path), Links: sf.Links}, nil
}

// settleSend sends the recorded request at once if it may, and says what
// became of it.
func (f *Files) settleSend(ctx context.Context, q store.Request, d store.SendDraft) (FileSendResult, error) {
	res := FileSendResult{Request: q.ID, State: RequestWaiting, Room: q.Room, Replaces: d.Replaces, Draft: d, Terms: q.Terms}
	if !d.Everyone {
		res.To = d.To
	}
	for _, x := range d.Files {
		res.Files = append(res.Files, core.FileRef{Name: x.Name, Size: x.Size, SHA384: x.SHA384, Type: x.Type})
	}
	msg, err := f.sendAlone(ctx, q, d)
	if err == nil {
		res.State, res.Message = RequestSent, msg
		return res, nil
	}
	slog.Info("a send with files waits for the person", "request", q.ID, "why", err)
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
