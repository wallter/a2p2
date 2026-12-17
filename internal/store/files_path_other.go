//go:build !darwin && !linux && !windows

package store

import (
	"errors"
	"os"
	"path/filepath"
)

func handlePath(f *os.File) (string, error) {
	p := filepath.Clean(f.Name())
	if !filepath.IsAbs(p) {
		return "", errors.New("files: the opened file has no absolute name")
	}
	return p, nil
}

var automountRoots []string

const atNoAutomount = 0
