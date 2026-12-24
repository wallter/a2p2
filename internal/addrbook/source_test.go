package addrbook

import "testing"

func TestSourceGroupKeysIPv4ByAddressAndIPv6BySlash64(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"198.51.100.7:4000":          "198.51.100.7",
		"198.51.100.7":               "198.51.100.7",
		"[::ffff:198.51.100.7]:4000": "198.51.100.7",
		"[2001:db8:1:2::1]:7423":     "2001:db8:1:2::/64",
		"[2001:db8:1:2:ffff::9]:1":   "2001:db8:1:2::/64",
		"2001:db8:1:3::1":            "2001:db8:1:3::/64",
		"[fe80::1%en0]:7423":         "fe80::/64",
		"not an address":             "not an address",
	} {
		if got := SourceGroup(in); got != want {
			t.Errorf("SourceGroup(%q) = %q, want %q", in, got, want)
		}
	}
}
