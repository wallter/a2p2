package web

import (
	"encoding/binary"
	"net/http"
)

func peerUID(r *http.Request) (int, bool) {
	client, server, ok := connTuple(r)
	if !ok {
		return 0, false
	}
	return procNetLookup([]string{"/proc/net/tcp", "/proc/net/tcp6"}, binary.NativeEndian, client, server)
}
