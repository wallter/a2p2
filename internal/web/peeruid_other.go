//go:build !linux

package web

import "net/http"

func peerUID(*http.Request) (int, bool) { return 0, false }
