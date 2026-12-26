package store

import (
	"io/fs"
	"os"
	"path"
	"strconv"
)

var linkStaged = (*os.Root).Link

// linkApproved puts the staged file in, which was synced when it was staged,
// in the place of its blob without writing it again. It is false if the file
// system cannot link it. What is hashed is the link, so that nothing which
// takes the staged name in between is sent.
func (s *Store) linkApproved(in *os.File, room, req string, idx int, sha string, size int64) (bool, error) {
	blobs, err := s.openDir(false, "blobs")
	if err != nil {
		return false, err
	}
	defer blobs.Close()
	tmp := path.Join(room, tmpName())
	if err := linkStaged(blobs, path.Join(".staging", req, strconv.Itoa(idx)), tmp); diskFault(err) != "" {
		return false, err
	} else if err != nil {
		return false, nil
	}
	// Renaming one name of a file to another name of it leaves both.
	defer blobs.Remove(tmp)
	if err := checkLinked(in, blobs, room, path.Base(tmp), sha, size); err != nil {
		return false, err
	}
	return true, blobs.Rename(tmp, path.Join(room, sha))
}

func checkLinked(in *os.File, blobs *os.Root, room, name, sha string, size int64) error {
	dir, err := blobs.OpenRoot(room)
	if err != nil {
		return err
	}
	defer dir.Close()
	f, err := openLeafNoFollow(dir, name, os.O_RDONLY, 0)
	if err != nil {
		return ErrStagingChanged
	}
	defer f.Close()
	var was, is fs.FileInfo
	if was, err = in.Stat(); err != nil {
		return err
	}
	if is, err = f.Stat(); err != nil {
		return err
	}
	if !os.SameFile(was, is) {
		return ErrStagingChanged
	}
	ok, err := handleHash(f, sha, size)
	if err == nil && !ok {
		err = ErrStagingChanged
	}
	return err
}
