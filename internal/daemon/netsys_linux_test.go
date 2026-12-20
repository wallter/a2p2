//go:build linux

package daemon

import (
	"strings"
	"testing"
)

func TestLinuxIPv6FlagsAreReadFromProc(t *testing.T) {
	t.Parallel()
	m := parseIfInet6(strings.NewReader("20010db8000000000000000000000005 02 40 00 00 eth0\n" +
		"20010db800000000000000000000abcd 02 40 00 01 eth0\n" +
		"20010db800000000000000000000dead 02 40 00 20 eth0\n"))
	if m["eth0 2001:db8::5"].temporary || !m["eth0 2001:db8::abcd"].temporary || !m["eth0 2001:db8::dead"].unusable {
		t.Fatalf("flags %+v", m)
	}

	_ = addrFlags()
	_ = localAddrs()
}
