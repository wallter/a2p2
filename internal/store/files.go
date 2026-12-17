package store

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

const (
	FilesOff   = "off"
	FilesCarry = "carry"
	FilesKeep  = "keep"
)

const (
	HowSent     = "sent"
	HowReceived = "received"
	HowLocal    = "local"
)

const (
	AnswerHas     = "has"
	AnswerNo      = "no"
	AnswerNotYet  = "not_yet"
	AnswerGaveUp  = "gave_up"
	AnswerBadFile = "bad_file"
	AnswerSlow    = "slow"
	AnswerFailed  = "failed"
)

const (
	ListInvalid     = "invalid"
	ListUnavailable = "unavailable"
	ListTrying      = "trying"
)

const RequestSendFiles = "send_files"

var (
	ErrNoSpace  = errors.New("files: the room's or the machine's file budget would be exceeded")
	ErrBadPath  = errors.New("files: not a path a2p2 writes")
	ErrBadBytes = errors.New("files: the bytes do not match their SHA-384")
)

type NoSpaceError struct {
	RoomUsed      int64
	RoomBudget    int64
	MachineUsed   int64
	MachineBudget int64
	Need          int64
}

func (e *NoSpaceError) Error() string        { return ErrNoSpace.Error() }
func (e *NoSpaceError) Is(target error) bool { return target == ErrNoSpace }

type FilePart struct {
	Room, Msg, SHA384 string
	Size, Have        int64
}

type FileObs struct {
	Peer   string
	Answer string
	At     time.Time
}

type FileWant struct {
	Room, Msg, Version, SHA384, Author string
	Size                               int64
	List                               bool
	At                                 time.Time
	Tries                              int
	Lapsed                             time.Time
	Sent                               time.Time

	Capped bool
}

type FileList struct {
	State string
	Fails int
	Next  time.Time
}

type FileCopy struct {
	Room, Msg, SHA384, Agent, Path, State string
	Size                                  int64
}

type StagedFile struct {
	N      int    `json:"n"`
	SHA384 string `json:"sha384"`
	Size   int64  `json:"size"`
	Kept   bool   `json:"kept,omitempty"`
}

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

const tmpPrefix = ".a2p2-tmp-"

const tmpBytes = 12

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

func (s *Store) UnknownFiles() int64 { return s.unknownFiles.Load() }

func (s *Store) UnknownBytes() int64 { return s.unknownBytes.Load() }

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

func (s *Store) FileRoot() string { return s.root }

func (s *Store) CopyPath(rel string) string { return s.abs(rel) }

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
	f, err := os.OpenFile(p, os.O_RDONLY|oNoFollow|oNonBlock, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return "", ErrNotRegular
	}
	h := sha512.New384()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func RemoteOrDevice(path string) bool { return remoteOrDevice(filepath.Clean(path)) }

type FileError struct {
	Op   string
	Code string
	err  error
}

func (e *FileError) Error() string { return "files: " + e.Op + ": " + e.Code }
func (e *FileError) Unwrap() error { return e.err }

func FileErrorOf(op string, err error) error { return fileErr(op, err) }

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
