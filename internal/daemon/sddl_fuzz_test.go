package daemon

import "testing"

func FuzzCheckSDDL(f *testing.F) {
	const user = "S-1-5-21-1-2-3-1001"
	f.Add(homeSDDL(user))
	f.Add("O:S-1-5-21-1-2-3-1001G:S-1-5-21-1-2-3-513D:P(A;OICI;FA;;;S-1-5-21-1-2-3-1001)(A;;FR;;;WD)")
	f.Add("D:(A;;FA;;;BA)")
	f.Add("")
	if err := checkSDDL(homeSDDL(user), user, []string{user, "S-1-5-18"}, `C:\home`, func(s string) string { return s }); err != nil {
		f.Fatalf("homeSDDL(%q) rejected by checkSDDL: %v", user, err)
	}
	f.Fuzz(func(t *testing.T, sddl string) {
		_, _, _, _ = splitSDDL(sddl)
		_ = checkSDDL(sddl, user, []string{user, "S-1-5-18"}, `C:\home`, func(s string) string { return s })
	})
}
