package node

import (
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/wallter/a2p2/internal/display"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

type FileSend struct {
	Draft
	Replaces string
	Files    []string

	asked time.Time // when RequestSend was called
}

type FileSendResult struct {
	Request  string            `json:"request"`
	State    string            `json:"state"`
	Room     string            `json:"room"`
	To       []core.Addressee  `json:"to,omitempty"`
	Replaces string            `json:"replaces,omitempty"`
	Files    []core.FileRef    `json:"files"`
	Message  string            `json:"message,omitempty"`
	Record   string            `json:"record,omitempty"` // Message, or what replaced its text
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
	return &UserError{Code: ErrorInvalid, Msg: "not enough space for files: " + fileSpaceReason("these need", e)}
}

func fileSpaceReason(need string, e *store.NoSpaceError) string {
	where, used, budget := "this room", e.RoomUsed, e.RoomBudget
	if e.RoomUsed+e.Need <= e.RoomBudget {
		where, used, budget = "this machine", e.MachineUsed, e.MachineBudget
	}
	free := max(budget-used, 0)
	// A rounded size can hide a shortfall of a few bytes.
	required, available := display.FormatBytesDetailed(e.Need), display.FormatBytesDetailed(free)
	return fmt.Sprintf("%s %s, and %s has %s free of %s", need, required, where, available, sizeWords(budget))
}

func sizeWords(n int64) string {
	return display.FormatBytes(n)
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
