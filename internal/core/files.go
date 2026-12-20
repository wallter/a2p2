package core

import (
	"encoding/hex"
	"errors"
	"strconv"
	"time"
	"unicode/utf8"
)

const (
	MaxFiles          = 8
	MaxFileSize       = 256 << 20
	MaxManifestBytes  = 16384
	MaxFileName       = 255
	MaxFileType       = 100
	RoomFileBudget    = 1 << 30
	MachineFileBudget = 4 << 30
	FileChunk         = 8 << 20
	MaxWants          = 16
	AuthorWantShare   = 4
	WantTries         = 3
	ListTries         = 8
	FileTransfers     = 8
	MaxFetchWaitMS    = 120000
	MaxRangeDigits    = 15
	FileMinRate       = 64 << 10
	MaxDownloads      = 64
	BusyTries         = 30
	UploadQueuePeer   = MaxWants
	UploadQueueAll    = 4 * FileTransfers
	saltBytes         = 16
)

const (
	WantLife        = 24 * time.Hour
	GaveUpLife      = 24 * time.Hour
	StagingLife     = 24 * time.Hour
	FileResponseMax = 120 * time.Second
	FileRateWindow  = 30 * time.Second
	DownloadLife    = 2 * time.Hour
	BusyRetry       = time.Second
	HolderDelayMax  = time.Hour
	BusyLong        = 30 * time.Second
	WantRepeat      = time.Minute
	UploadLife      = 10 * time.Minute
	ListRetryFirst  = time.Minute
	ListRetrySoon   = 5 * time.Second
	ListRetryMax    = time.Hour
)

func ValidSHA384(s string) bool { return isHash(s) }

func SHA384Hex(b []byte) string { return HashHex(b) }

type FileRef struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA384 string `json:"sha384"`
	Type   string `json:"type,omitempty"`
}

type Manifest struct {
	Salt  string
	Files []FileRef
}

var (
	ErrManifestJSON    = errors.New("file list: not strict json")
	ErrManifestVersion = errors.New("file list: unsupported version")
	ErrManifestField   = errors.New("file list: a field breaks its rule")
)

func ValidFileName(s string) bool {
	if s == "" || len(s) > MaxFileName || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r >= 0x80 && r <= 0x9f || r == '/' || r == '\\' {
			return false
		}
	}
	return true
}

func ValidFileType(s string) bool {
	if s == "" || len(s) > MaxFileType {
		return false
	}
	slash := -1
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '/':
			if slash >= 0 {
				return false
			}
			slash = i
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case c == '!' || c == '#' || c == '$' || c == '&' || c == '^' || c == '_' || c == '.' || c == '+' || c == '-':
		default:
			return false
		}
	}
	return slash > 0 && slash < len(s)-1
}

func NewSalt(random []byte) (string, error) {
	if len(random) != saltBytes {
		return "", errors.New("file list: salt needs 16 bytes")
	}
	return hex.EncodeToString(random), nil
}

func EncodeManifest(m Manifest) ([]byte, error) {
	var w jwriter
	w.int("v", 1)
	w.str("salt", m.Salt)
	b := []byte{'['}
	for i, f := range m.Files {
		if i > 0 {
			b = append(b, ',')
		}
		var fw jwriter
		fw.str("name", f.Name)
		fw.int("size", f.Size)
		fw.str("sha384", f.SHA384)
		fw.str("type", f.Type)
		b = append(b, fw.end()...)
	}
	w.raw("files", append(b, ']'))
	out := w.end()
	if _, err := ParseManifest(out); err != nil {
		return nil, err
	}
	return out, nil
}

func ParseManifest(b []byte) (Manifest, error) {
	if len(b) > MaxManifestBytes {
		return Manifest{}, ErrManifestField
	}
	v, err := parseStrict(b)
	if err != nil || v.kind != jObject || !v.noNull() {
		return Manifest{}, ErrManifestJSON
	}
	var m Manifest
	var ver int64
	var files *jvalue
	for i := range v.obj {
		k, x := v.obj[i].key, v.obj[i].val
		switch k {
		case "v":
			n, ok := x.integer()
			if !ok {
				return Manifest{}, ErrManifestField
			}
			ver = n
		case "salt":
			if x.kind != jString || !isHex(x.str, 2*saltBytes) {
				return Manifest{}, ErrManifestField
			}
			m.Salt = x.str
		case "files":
			files = &v.obj[i].val
		}
	}
	switch {
	case ver != 1:
		return Manifest{}, ErrManifestVersion
	case m.Salt == "" || files == nil || files.kind != jArray || len(files.arr) < 1 || len(files.arr) > MaxFiles:
		return Manifest{}, ErrManifestField
	}
	seen := map[string]bool{}
	for _, e := range files.arr {
		if e.kind != jObject {
			return Manifest{}, ErrManifestField
		}
		var f FileRef
		var hasSize bool
		for _, fm := range e.obj {
			x := fm.val
			switch fm.key {
			case "name":
				if x.kind != jString || !ValidFileName(x.str) {
					return Manifest{}, ErrManifestField
				}
				f.Name = x.str
			case "size":
				n, ok := x.integer()
				if !ok || n < 1 || n > MaxFileSize {
					return Manifest{}, ErrManifestField
				}
				f.Size, hasSize = n, true
			case "sha384":
				if x.kind != jString || !isHash(x.str) {
					return Manifest{}, ErrManifestField
				}
				f.SHA384 = x.str
			case "type":
				if x.kind != jString || !ValidFileType(x.str) {
					return Manifest{}, ErrManifestField
				}
				f.Type = x.str
			}
		}
		if f.Name == "" || !hasSize || f.SHA384 == "" || seen[f.SHA384] {
			return Manifest{}, ErrManifestField
		}
		seen[f.SHA384] = true
		m.Files = append(m.Files, f)
	}
	return m, nil
}

func FormatOffset(n int64) string { return strconv.FormatInt(n, 10) }

func ParseOffset(s string) (int64, bool) {
	if s == "" || len(s) > MaxRangeDigits || len(s) > 1 && s[0] == '0' {
		return 0, false
	}
	var n int64
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int64(c-'0')
	}
	return n, true
}
