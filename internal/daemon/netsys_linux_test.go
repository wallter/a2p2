//go:build linux

package daemon

import (
	"strings"
	"testing"
)

// The IPv6 flags of /proc/net/if_inet6 mark temporary and unusable
// addresses. The real /proc of the machine running the test is read too,
// and must not fail whether or not it has IPv6.
func TestLinuxIPv6FlagsAreReadFromProc(t *testing.T) {
	m := parseIfInet6(strings.NewReader("20010db8000000000000000000000005 02 40 00 00 eth0\n" +
		"20010db800000000000000000000abcd 02 40 00 01 eth0\n" +
		"20010db800000000000000000000dead 02 40 00 20 eth0\n"))
	if m["eth0 2001:db8::5"].temporary || !m["eth0 2001:db8::abcd"].temporary || !m["eth0 2001:db8::dead"].unusable {
		t.Fatalf("flags %+v", m)
	}
	// This system's own files: read without error or panic, whatever they
	// hold (a container may have no IPv6).
	_ = addrFlags()
	_ = localAddrs()
}
