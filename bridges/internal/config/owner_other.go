//go:build !unix

package config

import "os"

// ownedByMe is not checked on Windows yet: the home's access control list
// is not read (docs/BRIDGES.md, phase 1 as built).
func ownedByMe(os.FileInfo, string) error { return nil }
