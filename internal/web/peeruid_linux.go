package web

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
)

func peerUID(r *http.Request) (int, bool) {
	client, server, ok := connTuple(r)
	if !ok {
		return 0, false
	}
	return procNetLookup([]string{"/proc/net/tcp", "/proc/net/tcp6"}, binary.NativeEndian, client, server)
}

func connTuple(r *http.Request) (client, server netip.AddrPort, ok bool) {
	local, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if local == nil {
		return client, server, false
	}
	s, err1 := netip.ParseAddrPort(local.String())
	c, err2 := netip.ParseAddrPort(r.RemoteAddr)
	if err1 != nil || err2 != nil {
		return client, server, false
	}
	return unmapAP(c), unmapAP(s), true
}

func unmapAP(ap netip.AddrPort) netip.AddrPort {
	return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
}

const (
	tcpTimeWait = 0x06
	tcpListen   = 0x0A
)

var errProcNet = errors.New("unreadable /proc/net/tcp line")

func procNetMatches(text string, order binary.ByteOrder, client, server netip.AddrPort) ([]int, error) {
	var uids []int
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] == "sl" {
			continue
		}
		if len(f) < 8 {
			return nil, errProcNet
		}
		local, err1 := procNetAddr(f[1], order)
		remote, err2 := procNetAddr(f[2], order)
		st, err3 := strconv.ParseUint(f[3], 16, 8)
		uid, err4 := strconv.Atoi(f[7])
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil || uid < 0 {
			return nil, errProcNet
		}
		if st == tcpTimeWait || st == tcpListen || local != client || remote != server {
			continue
		}
		uids = append(uids, uid)
	}
	return uids, nil
}

func procNetAddr(s string, order binary.ByteOrder) (netip.AddrPort, error) {
	a, p, ok := strings.Cut(s, ":")
	if !ok {
		return netip.AddrPort{}, errProcNet
	}
	port, err := strconv.ParseUint(p, 16, 16)
	if err != nil || len(p) != 4 {
		return netip.AddrPort{}, errProcNet
	}
	raw, err := hex.DecodeString(a)
	if err != nil || (len(raw) != 4 && len(raw) != 16) {
		return netip.AddrPort{}, errProcNet
	}
	b := make([]byte, len(raw))

	for i := 0; i < len(raw); i += 4 {
		order.PutUint32(b[i:], binary.BigEndian.Uint32(raw[i:]))
	}
	addr, _ := netip.AddrFromSlice(b)
	return netip.AddrPortFrom(addr.Unmap(), uint16(port)), nil
}

func procNetLookup(files []string, order binary.ByteOrder, client, server netip.AddrPort) (int, bool) {
	for try := 0; try < 3; try++ {
		var uids []int
		for i, f := range files {
			b, err := os.ReadFile(f)
			if i > 0 && errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return 0, false
			}
			m, err := procNetMatches(string(b), order, client, server)
			if err != nil {
				return 0, false
			}
			uids = append(uids, m...)
		}
		switch len(uids) {
		case 0:
			continue
		case 1:
			return uids[0], true
		default:
			return 0, false
		}
	}
	return 0, false
}
