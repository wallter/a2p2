// INVARIANT: Attachment rules F1-F11 (FINDINGS.md "Attachments") as executable model code.
package delivery

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	MaxFileSize = 256 << 20
	MaxManifest = 16384
	MaxFiles    = 8
	MaxWants    = 16
	WantLife    = Day
	WantTries   = 3
	ListTries   = 8

	AuthorWantShare = 4
)

type FileRef struct {
	Name string
	Size int
	Hash string
}

type FileMode uint8

const (
	Carry FileMode = iota
	FilesOff
	Keep
)

func encodeManifest(salt string, files []FileRef) string {
	var b strings.Builder
	b.WriteString("a2p2-manifest|" + salt)
	for _, f := range files {
		fmt.Fprintf(&b, "|%d:%s:%s", f.Size, f.Hash, f.Name)
	}
	return b.String()
}

func parseManifest(data string) ([]FileRef, bool) {
	parts := strings.Split(data, "|")
	if len(parts) < 3 || len(parts) > 2+MaxFiles || parts[0] != "a2p2-manifest" || len(data) > MaxManifest {
		return nil, false
	}
	var out []FileRef
	seen := map[string]bool{}
	for _, p := range parts[2:] {
		f := strings.SplitN(p, ":", 3)
		if len(f) != 3 {
			return nil, false
		}
		n, err := strconv.Atoi(f[0])
		if err != nil || n < 1 || n > MaxFileSize || len(f[1]) != 96 || seen[f[1]] ||
			f[2] == "" || len(f[2]) > 255 || strings.ContainsAny(f[2], "/\\") {
			return nil, false
		}
		for _, c := range f[1] {
			if !strings.ContainsRune("0123456789abcdef", c) {
				return nil, false
			}
		}
		seen[f[1]] = true
		out = append(out, FileRef{Name: f[2], Size: n, Hash: f[1]})
	}
	return out, true
}

type pkey struct {
	msg  RecordID
	hash string
}

type ckey struct {
	agent string
	msg   RecordID
	hash  string
}

type fileHeld struct {
	data  string
	serve map[RecordID]bool
	local map[RecordID]bool
}

type partHeld struct {
	data string
	size int
}

type Answer uint8

const (
	AnsHas Answer = iota + 1
	AnsNo
	AnsNotYet
	AnsGaveUp
)

type FileObs struct {
	Machine MachineID
	At      Time
	Answer  Answer
}

type stagedSend struct {
	at      Time
	data    map[string]string
	replace RecordID
	base    RecordID
	kept    []string
}

type wantJob struct {
	from  MachineID
	ver   RecordID
	at    Time
	size  int
	tries int
}

type listTry struct {
	fails int
}

type fileState struct {
	held    map[string]*fileHeld
	partial map[pkey]*partHeld
	obs     map[pkey]map[MachineID]FileObs
	copies  map[ckey]string
	staged  map[int]*stagedSend
	want    map[pkey]wantJob
	lapsed  map[pkey]Time
	lists   map[pkey]listTry
	invalid map[string]bool
	mode    FileMode
	budget  int

	disk  map[string]bool
	queue []string
	fail  string
	crash bool
	hold  bool
}

func newFileState() *fileState {
	return &fileState{held: map[string]*fileHeld{}, partial: map[pkey]*partHeld{},
		obs: map[pkey]map[MachineID]FileObs{}, copies: map[ckey]string{}, staged: map[int]*stagedSend{},
		want: map[pkey]wantJob{}, lapsed: map[pkey]Time{}, lists: map[pkey]listTry{}, invalid: map[string]bool{},
		disk: map[string]bool{}}
}

func (f *fileState) clone() *fileState {
	c := newFileState()
	c.mode, c.budget, c.fail, c.crash = f.mode, f.budget, f.fail, f.crash
	for h, x := range f.held {
		y := &fileHeld{data: x.data, serve: map[RecordID]bool{}, local: map[RecordID]bool{}}
		for k := range x.serve {
			y.serve[k] = true
		}
		for k := range x.local {
			y.local[k] = true
		}
		c.held[h] = y
	}
	for k, p := range f.partial {
		q := *p
		c.partial[k] = &q
	}
	for k, m := range f.obs {
		n := map[MachineID]FileObs{}
		for a, b := range m {
			n[a] = b
		}
		c.obs[k] = n
	}
	for k, v := range f.copies {
		c.copies[k] = v
	}
	for k, v := range f.staged {
		c.staged[k] = v
	}
	for k, v := range f.want {
		c.want[k] = v
	}
	for k, v := range f.lapsed {
		c.lapsed[k] = v
	}
	for k, v := range f.lists {
		c.lists[k] = v
	}
	for k := range f.invalid {
		c.invalid[k] = true
	}
	for k := range f.disk {
		c.disk[k] = true
	}
	c.queue = append([]string(nil), f.queue...)
	return c
}

func (f *fileState) empty() bool {
	return len(f.held) == 0 && len(f.partial) == 0 && len(f.copies) == 0 && len(f.staged) == 0 &&
		len(f.want) == 0 && len(f.disk) == 0 && len(f.lapsed) == 0 && len(f.lists) == 0
}

func blobPath(h string) string         { return "blob/" + h }
func partPath(k pkey) string           { return "part/" + string(k.msg) + "/" + k.hash }
func copyPath(k ckey) string           { return "copy/" + k.agent + "/" + string(k.msg) + "/" + k.hash }
func stagePath(n int, h string) string { return fmt.Sprintf("stage/%d/%s", n, h) }
func tmpPath(p string) string          { return "tmp/" + p }

func (f *fileState) rowPaths() map[string]bool {
	out := map[string]bool{}
	for h := range f.held {
		out[blobPath(h)] = true
	}
	for k := range f.partial {
		out[partPath(k)] = true
	}
	for k := range f.copies {
		out[copyPath(k)] = true
	}
	for n, s := range f.staged {
		for h := range s.data {
			out[stagePath(n, h)] = true
		}
	}
	return out
}

func (f *fileState) used() int {
	n := 0
	for _, x := range f.held {
		n += len(x.data)
	}
	for _, p := range f.partial {
		n += p.size
	}
	for _, c := range f.copies {
		n += len(c)
	}
	for _, s := range f.staged {
		for _, d := range s.data {
			n += len(d)
		}
	}
	for k, j := range f.want {
		if f.partial[k] == nil {
			n += j.size
		}
	}
	return n
}

func (f *fileState) reservedFor(author MachineID) int {
	n := 0
	for _, j := range f.want {
		if j.from == author {
			n += j.size
		}
	}
	return n
}

func (f *fileState) authorFits(author MachineID, size int) bool {
	return f.budget == 0 || f.reservedFor(author)+size <= f.budget/AuthorWantShare
}

func (f *fileState) wanting(k pkey) bool   { _, ok := f.want[k]; return ok }
func (f *fileState) hasLapsed(k pkey) bool { _, ok := f.lapsed[k]; return ok }

func (f *fileState) fits(n int) bool { return f.budget == 0 || f.used()+n <= f.budget }

func (f *fileState) flush() {
	if f.crash || f.hold {
		return
	}
	if f.fail == "commit" && len(f.queue) > 0 {
		f.fail, f.crash = "", true
		return
	}
	rows := f.rowPaths()
	for _, p := range f.queue {
		if !rows[p] {
			delete(f.disk, p)
		}
	}
	f.queue = nil
}

func (f *fileState) unqueue(p string) {
	out := f.queue[:0]
	for _, q := range f.queue {
		if q != p {
			out = append(out, q)
		}
	}
	f.queue = out
}

func (f *fileState) reconcile() {
	rows := f.rowPaths()
	for _, p := range f.queue {
		if !rows[p] {
			delete(f.disk, p)
		}
	}
	f.queue = nil
	for p := range f.disk {
		if !rows[p] {
			delete(f.disk, p)
		}
	}
	f.crash = false
}

var (
	ErrFileGone    = errors.New("no version of the message this machine may keep refers to the file")
	ErrNotHeldFile = errors.New("not held: the server does not hold the file for that message, or may not serve it")
	ErrNotYet      = errors.New("not yet: the server will carry the file; ask again later")
	ErrNoDial      = errors.New("the server takes no connections; it was asked to upload when it next connects")
	ErrBadFile     = errors.New("the bytes received do not match the reference")
	ErrNoSpace     = errors.New("the room's file budget on this machine would be exceeded")
	ErrTooLarge    = errors.New("the reference is over the size limit")
	ErrNoProposal  = errors.New("no such request waiting for a person")
	ErrStopped     = errors.New("the machine stopped (an injected crash); nothing was written")
)
