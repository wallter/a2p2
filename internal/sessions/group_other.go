//go:build !unix

package sessions

import "os/exec"

func ownGroup(*exec.Cmd) {}
