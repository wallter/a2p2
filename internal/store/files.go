package store

// Attachments (DESIGN section 12, PROTOCOL 10.8): migration 13, the
// content-addressed directory under the home, and the rows that make
// bytes live. Rules [F1], [F7] and [F10] of internal/model/delivery.
//
// Bytes and their directory are synced before the row that makes them
// live commits. A send's record and its file rows commit in one
// transaction after its bytes are safe. Deletion is by rows: the
// transaction that drops a row queues its path in file_trash, and the
// queue runs after the commit, skipping (and taking off the queue) any
// path a live row names again. fileMu serialises every step that puts
// bytes at a path with the queue's run, so a path being acquired again is
// never unlinked between its bytes and its row. A start runs the queue and
// removes temporary files, files no row names and copies still being
// written (ReconcileFiles).
//
// This file holds the vocabulary every part uses — the settings, the row
// types, the paths, the budgets and the FileError; the reads, sends,
// staging, the deletion queue and the rest are in the files_*.go files,
// named for what they do.

import (
	"crypto/rand"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// A room's setting for files (PROTOCOL 10.5).
const (
	FilesOff   = "off"
	FilesCarry = "carry" // the default
	FilesKeep  = "keep"
)

// How bytes are held for a message (file_for.how).
const (
	HowSent     = "sent"     // this machine wrote the message
	HowReceived = "received" // fetched, carried or uploaded for this message
	HowLocal    = "local"    // held for another message; usable here, never served for this one
)

// Answers about a file, as file_obs records them.
const (
	AnswerHas        = "has"
	AnswerNo         = "no"
	AnswerNotYet     = "not_yet"
	AnswerGaveUp     = "gave_up"
	AnswerOldVersion = "old_version"
	AnswerBadFile    = "bad_file"
	AnswerSlow       = "slow"
	AnswerFailed     = "failed" // unreachable or refused for another reason
)

// States of a manifest that is not here (file_lists.state).
const (
	ListInvalid     = "invalid"
	ListUnavailable = "unavailable"
	ListTrying      = "trying" // failed answers counted, not yet unavailable
)

// RequestSendFiles is the kind of a request to send files (PROTOCOL
// 10.6), beside the log-entry kinds.
const RequestSendFiles = "send_files"

// Errors of the file methods.
var (
	ErrNoSpace  = errors.New("files: the room's or the machine's file budget would be exceeded")
	ErrBadPath  = errors.New("files: not a path a2p2 writes")
	ErrBadBytes = errors.New("files: the bytes do not match their SHA-384")
)

// NoSpaceError is ErrNoSpace with the numbers behind the refusal, so a
// refusal can say how much of how much is used (D107): what the room and
// the machine hold, staging reservations counted, against their budgets,
// and the bytes asked. errors.Is(err, ErrNoSpace) holds for it.
type NoSpaceError struct {
	RoomUsed      int64 // bytes the room holds, with the staging reservations
	RoomBudget    int64
	MachineUsed   int64 // bytes the machine holds, with the staging reservations
	MachineBudget int64
	Need          int64 // bytes the refused operation asked for
}

func (e *NoSpaceError) Error() string        { return ErrNoSpace.Error() }
func (e *NoSpaceError) Is(target error) bool { return target == ErrNoSpace }

// FilePart is a download in progress for one message.
type FilePart struct {
	Room, Msg, SHA384 string
	Size, Have        int64
}

// FileObs is one dated answer from a peer about a file of a message.
type FileObs struct {
	Peer   string
	Answer string
	At     time.Time
}

// FileWant is one want, or carry job (PROTOCOL 10.4, 10.5).
type FileWant struct {
	Room, Msg, Version, SHA384, Author string
	Size                               int64 // reserved; a manifest's is 0
	List                               bool  // the want is for the version's manifest
	At                                 time.Time
	Tries                              int
	Lapsed                             time.Time // zero while it lives
	Sent                               time.Time
	// Capped, when issuing, marks a want no agent of this machine asked
	// for (a carry job, the setting keep): with the room's other live
	// wants of the same author, each counted by its whole size (what it
	// reserves, or its part occupies), it reserves at most
	// 1/core.AuthorWantShare of the room budget (F10). Not stored.
	Capped bool
}

// FileList is what is known of a manifest that is not here.
type FileList struct {
	State string
	Fails int
	Next  time.Time
}

// FileCopy is a copy written for an agent.
type FileCopy struct {
	Room, Msg, SHA384, Agent, Path, State string
	Size                                  int64
}

// StagedFile is one file of a send waiting for a person: its bytes are
// at StagePath(request, N), or, when Kept, held already for the message
// being replaced.
type StagedFile struct {
	N      int    `json:"n"`
	SHA384 string `json:"sha384"`
	Size   int64  `json:"size"`
	Kept   bool   `json:"kept,omitempty"`
}

// the part of a send request's draft the store reads.
type draftFiles struct {
	Files []StagedFile `json:"files"`
}

func validRoomID(s string) bool { return core.ValidRoom(s) }
func validMsgID(s string) bool  { return len(s) == core.IDHexLen && isLowerHex(s) }
func validReqID(s string) bool {
	return strings.HasPrefix(s, "q_") && len(s) == 34 && isLowerHex(s[2:])
}
func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return s != ""
}

// Paths, relative to the file root, with forward slashes.
func blobRel(room, sha string) string      { return "blobs/" + room + "/" + sha }
func partRel(room, msg, sha string) string { return "blobs/" + room + "/part/" + msg + "/" + sha }
func stageDirRel(req string) string        { return "blobs/.staging/" + req }
func stageRel(req string, n int) string    { return stageDirRel(req) + "/" + strconv.Itoa(n) }
func copyDirRel(room string) string        { return "files/" + room }
func copyRel(room, name string) string     { return copyDirRel(room) + "/" + name }
func (s *Store) abs(rel string) string     { return filepath.Join(s.root, filepath.FromSlash(rel)) }
func tmpName() string {
	var b [tmpBytes]byte
	rand.Read(b[:])
	return tmpPrefix + hex.EncodeToString(b[:])
}
func checkIDs(room, msg, sha string) bool {
	return validRoomID(room) && validMsgID(msg) && core.ValidSHA384(sha)
}
func (s *Store) blobPath(room, sha string) string { return s.abs(blobRel(room, sha)) }

// tmpPrefix starts the name of every temporary file a2p2 writes; a start
// removes them all.
const tmpPrefix = ".a2p2-tmp-"

// tmpBytes is how many random bytes follow tmpPrefix, in lowercase hex.
const tmpBytes = 12

// isTmpName says whether n is exactly a name tmpName generates: tmpPrefix
// and 2*tmpBytes lowercase hexadecimal characters, nothing else. Only such
// a name is removed as a temporary file; a name that merely resembles one
// is left and counted as unknown [F4].
func isTmpName(n string) bool {
	h, ok := strings.CutPrefix(n, tmpPrefix)
	if !ok || len(h) != 2*tmpBytes {
		return false
	}
	for _, c := range h {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// UnknownFiles is how many files under blobs/ the last start found with
// a name a2p2 does not generate, and left alone [K3].
func (s *Store) UnknownFiles() int64 { return s.unknownFiles.Load() }

// UnknownBytes is the total size of those files, so a person knows how
// much there is to clean up.
func (s *Store) UnknownBytes() int64 { return s.unknownBytes.Load() }

// SnapshotFile creates a new, empty private file (mode 0600) for the
// snapshot a download from the page serves. A snapshot lives under the
// home with a temporary file's name, blobs/.a2p2-tmp-<24 hex>, so one a
// crash leaves behind is removed by the next start (ReconcileFiles); the
// caller removes it when the download ends.
func (s *Store) SnapshotFile() (*os.File, error) {
	dir := s.abs("blobs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fileErr("write", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, tmpName()), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fileErr("write", err)
	}
	return f, nil
}

// FileRoot is the directory under which blobs/ and files/ live: the
// directory of the database.
func (s *Store) FileRoot() string { return s.root }

// CopyPath is the absolute path of a copy written for an agent.
func (s *Store) CopyPath(rel string) string { return s.abs(rel) }

// SetFileBudgets lowers the budgets of [F7] for this store (tests; 0
// keeps the default).
func (s *Store) SetFileBudgets(room, machine int64) {
	s.roomBudget, s.machineBudget = room, machine
}

func (s *Store) budgets() (int64, int64) {
	r, m := int64(core.RoomFileBudget), int64(core.MachineFileBudget)
	if s.roomBudget > 0 {
		r = s.roomBudget
	}
	if s.machineBudget > 0 {
		m = s.machineBudget
	}
	return r, m
}

// mkdirSynced creates dir and any missing parent, syncing each parent a
// directory was created in, so rows that depend on the directory never
// commit before it is durable (finding 6).
func (s *Store) mkdirSynced(dir string) error {
	if st, err := os.Lstat(dir); err == nil {
		if !st.IsDir() {
			return ErrBadPath
		}
		return nil
	}
	parent := filepath.Dir(dir)
	if parent != dir {
		if err := s.mkdirSynced(parent); err != nil {
			return err
		}
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return syncDir(parent)
}

func fileSHA384(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha512.New384()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// RemoteOrDevice reports a path that is refused before any I/O
// [fix-files-b 7]: on Windows anything but a drive letter, a colon and a
// separator followed by plain names (no UNC path, no \\?\, \\.\ or \??\
// namespace, no stream after a colon, no reserved device name); on Unix a
// path under /dev, /proc, /sys, /net or, on macOS, another automount
// point — except the ordinary files in memory under /dev/shm (D107).
// OpenSource checks it on every path it reaches, links followed
// included, before it touches that path.
func RemoteOrDevice(path string) bool { return remoteOrDevice(filepath.Clean(path)) }

// FileError is an error of a file operation that names the operation and
// a code, never a path [fix-files-b 8].
type FileError struct {
	Op   string // open, stat, path, read, write
	Code string // not_found, permission, not_regular, too_large, remote_or_device, changed, empty, io
	err  error  // a sentinel without a path, for errors.Is
}

func (e *FileError) Error() string { return "files: " + e.Op + ": " + e.Code }
func (e *FileError) Unwrap() error { return e.err }

// FileErrorOf is fileErr for a caller outside the store that touched a
// path itself (the node's size check before staging).
func FileErrorOf(op string, err error) error { return fileErr(op, err) }

// fileErr turns an error of the os package (which names its path) into a
// FileError that does not.
func fileErr(op string, err error) error {
	var fe *FileError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &fe):
		return err
	case errors.Is(err, fs.ErrNotExist):
		return &FileError{Op: op, Code: "not_found", err: fs.ErrNotExist}
	case errors.Is(err, fs.ErrPermission):
		return &FileError{Op: op, Code: "permission", err: fs.ErrPermission}
	}
	return &FileError{Op: op, Code: "io"}
}
