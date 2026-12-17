package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

type Source struct {
	f     *os.File
	Path  string
	Size  int64
	Links int
}

func (src *Source) Close() error {
	if src == nil || src.f == nil {
		return nil
	}
	return src.f.Close()
}

var ErrHomeFile = &FileError{Op: "open", Code: "home"}

var errLinkLoop = &FileError{Op: "open", Code: "links"}

const maxSourceLinks = 40

var sourceLooked, sourceChecked func(path string)

func (s *Store) OpenSource(path string) (*Source, error) {
	if !filepath.IsAbs(path) {
		return nil, ErrBadPath
	}
	home, err := s.homeIDs()
	if err != nil {
		return nil, ErrHomeFile
	}
	f, resolved, err := walkSource(path, home)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
		}
	}()
	if stageOpened != nil {
		stageOpened()
	}
	st, err := f.Stat()
	if err != nil {
		return nil, fileErr("stat", err)
	}
	if !st.Mode().IsRegular() {
		return nil, ErrNotRegular
	}

	shown, err := handlePath(f)
	if err != nil {
		return nil, fileErr("path", err)
	}
	if RemoteOrDevice(shown) && !mappedShare(resolved, shown, driveRemote) {
		return nil, ErrRemoteOrDevice
	}
	n := linkCount(f)
	if s.linkedHomeFile(st, n) {
		return nil, ErrHomeFile
	}
	src := &Source{f: f, Path: shown, Size: st.Size()}
	if n > 1 {
		src.Links = n
	}
	ok = true
	return src, nil
}

type walkDir interface {
	lstat(name string) (walkEntry, error)
	readlink(name string) (string, error)
	openFile(name, full string, e walkEntry) (*os.File, error)
	openDir(name, full string, e walkEntry) (walkDir, error)
	info() (fs.FileInfo, error)
	close()
}

func walkSource(path string, home homeIDs) (*os.File, string, error) {
	sep := string(os.PathSeparator)
	p := filepath.Clean(path)
	links := 0
restart:
	if RemoteOrDevice(p) {
		return nil, "", ErrRemoteOrDevice
	}
	vol := filepath.VolumeName(p)
	var parts []string
	for _, x := range strings.Split(p[len(vol):], sep) {
		if x != "" {
			parts = append(parts, x)
		}
	}
	if len(parts) == 0 {
		return nil, "", ErrNotRegular
	}
	cur := vol + sep
	dir, err := openWalkRoot(cur)
	if err != nil {
		return nil, "", fileErr("open", err)
	}
	inHome := false
	if st, err := dir.info(); err != nil {
		dir.close()
		return nil, "", fileErr("open", err)
	} else {
		inHome = os.SameFile(st, home.root)
	}
	for i, part := range parts {
		next := filepath.Join(cur, part)
		if RemoteOrDevice(next) {
			dir.close()
			return nil, "", ErrRemoteOrDevice
		}
		if sourceLooked != nil {
			sourceLooked(next)
		}
		fi, err := dir.lstat(part)
		if err != nil {
			dir.close()
			return nil, "", fileErr("open", err)
		}
		if sourceChecked != nil {
			sourceChecked(next)
		}
		if fi.mode&(os.ModeSymlink|os.ModeIrregular) != 0 {
			t, err := dir.readlink(part)
			switch {
			case err != nil && fi.mode&os.ModeSymlink != 0:
				dir.close()
				return nil, "", fileErr("open", err)
			case err == nil:
				dir.close()
				links++
				if links > maxSourceLinks {
					return nil, "", errLinkLoop
				}
				t = linkTarget(t)
				switch {
				case filepath.IsAbs(t):
				case filepath.VolumeName(t) == "" && strings.HasPrefix(t, sep):
					t = vol + t
				default:
					t = filepath.Join(cur, t)
				}
				p = filepath.Clean(filepath.Join(append([]string{t}, parts[i+1:]...)...))
				goto restart
			}
		}
		if i == len(parts)-1 {

			if inHome {
				dir.close()
				return nil, "", ErrHomeFile
			}
			if !fi.mode.IsRegular() {
				dir.close()
				return nil, "", ErrNotRegular
			}

			f, err := dir.openFile(part, next, fi)
			dir.close()
			if errors.Is(err, errSwapped) {
				return nil, "", errSwapped
			}
			if err != nil {
				return nil, "", fileErr("open", err)
			}
			return f, next, nil
		}
		if !fi.mode.IsDir() {
			dir.close()
			return nil, "", &FileError{Op: "open", Code: "not_found", err: os.ErrNotExist}
		}
		sub, err := dir.openDir(part, next, fi)
		dir.close()
		if errors.Is(err, errSwapped) {
			return nil, "", errSwapped
		}
		if err != nil {
			return nil, "", fileErr("open", err)
		}
		st, err := sub.info()
		if err != nil {
			sub.close()
			return nil, "", fileErr("open", err)
		}
		if inHome && (home.copies == nil || !os.SameFile(st, home.copies)) {
			sub.close()
			return nil, "", ErrHomeFile
		}
		inHome = os.SameFile(st, home.root)
		dir, cur = sub, next
	}
	panic("unreachable")
}

var errSwapped = &FileError{Op: "open", Code: "changed"}

func mappedShare(resolved, shown string, driveRemote func(root string) bool) bool {
	if len(resolved) < 3 || resolved[1] != ':' || windowsRemoteOrDevice(resolved) {
		return false
	}
	rest, ok := strings.CutPrefix(shown, `\\`)
	if !ok || strings.HasPrefix(rest, `?`) || strings.HasPrefix(rest, `.`) || strings.ContainsAny(rest, `:*?"<>|`) {
		return false
	}
	return driveRemote(resolved[:2] + `\`)
}

func windowsRemoteOrDevice(path string) bool {
	if len(path) < 3 || path[1] != ':' || !(path[0] >= 'A' && path[0] <= 'Z' || path[0] >= 'a' && path[0] <= 'z') ||
		path[2] != '\\' && path[2] != '/' {
		return true
	}
	rest := path[3:]
	if strings.ContainsAny(rest, `:*?"<>|`) {
		return true
	}
	for _, part := range strings.FieldsFunc(rest, func(r rune) bool { return r == '\\' || r == '/' }) {
		stem := strings.ToUpper(strings.SplitN(part, ".", 2)[0])
		if windowsReserved[strings.TrimRight(stem, " ")] {
			return true
		}
	}
	return false
}

type homeIDs struct{ root, copies os.FileInfo }

func (s *Store) homeIDs() (homeIDs, error) {
	root, err := os.Stat(s.root)
	if err != nil {
		return homeIDs{}, err
	}
	h := homeIDs{root: root}
	if c, err := os.Lstat(filepath.Join(s.root, copyDirRel(""))); err == nil && c.IsDir() {
		h.copies = c
	}
	return h, nil
}

func (s *Store) linkedHomeFile(st os.FileInfo, links int) bool {
	if links == 1 {
		return false
	}
	copies := filepath.Join(s.root, copyDirRel(""))
	found := false
	err := filepath.WalkDir(s.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && p == copies {
			return filepath.SkipDir
		}
		if !d.Type().IsRegular() {
			return nil
		}
		fi, err := homeEntryInfo(d)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil
		case err != nil:
			return err
		case os.SameFile(st, fi):
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found || err != nil
}

var homeEntryInfo = func(d fs.DirEntry) (fs.FileInfo, error) { return d.Info() }

func (s *Store) StagedHomeFile(path, sha string) bool {
	homes := []string{filepath.Clean(s.root)}
	if r, err := filepath.EvalSymlinks(s.root); err == nil {
		homes = append(homes, r)
	}
	p := filepath.Clean(path)
	sep := string(os.PathSeparator)
	for _, h := range homes {
		if len(p) > len(h) && strings.EqualFold(p[:len(h)], h) && p[len(h):len(h)+1] == sep {
			rest := p[len(h)+1:]
			if !(len(rest) > 6 && strings.EqualFold(rest[:6], "files"+sep)) {
				return true
			}
		}
	}
	es, err := os.ReadDir(s.root)
	if err != nil {
		return true
	}
	for _, e := range es {
		fi, err := e.Info()
		if err != nil || !fi.Mode().IsRegular() || fi.Size() > homeKeyMax {
			continue
		}
		if got, err := fileSHA384(filepath.Join(s.root, e.Name())); err == nil && got == sha {
			return true
		}
	}
	return false
}

const homeKeyMax = 64 << 10
