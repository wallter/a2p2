package daemon

import (
	"fmt"
	"strings"
)

var trustedSIDs = map[string]bool{
	"SY": true, "S-1-5-18": true,
	"BA": true, "S-1-5-32-544": true,
	"CO": true, "S-1-3-0": true,
	"OW": true, "S-1-3-4": true,
}

func homeSDDL(user string) string {
	return "O:" + user + "D:P(A;OICI;FA;;;" + user + ")"
}

// WHY: resolve Windows SDDL two-letter aliases (LA/BA) via sid() so current-user ownership matches; nil sid keeps raw strings in tests.
func checkSDDL(sddl, user string, owners []string, home string, sid func(string) string) error {
	if sid == nil {
		sid = func(s string) string { return s }
	}
	canon := func(s string) string { return strings.ToUpper(sid(s)) }
	owner, dacl, hasDACL, err := splitSDDL(sddl)
	if err == nil && !hasDACL {
		err = fmt.Errorf("no DACL in %q", sddl)
	}
	if err != nil {
		return fmt.Errorf("%s: cannot read its access control list: %w", home, err)
	}
	ok := false
	for _, o := range owners {
		if o != "" && canon(owner) == canon(o) {
			ok = true
		}
	}
	if !ok {
		return fmt.Errorf("%s is owned by another user (%s)", home, named(owner, sid))
	}
	fix := fmt.Sprintf("remove it and let a2p2 create it, or run: icacls \"%s\" /inheritance:r /grant:r \"%%USERNAME%%:(OI)(CI)F\" and remove the other entries", home)
	if strings.HasPrefix(dacl, "NO_ACCESS_CONTROL") {
		return fmt.Errorf("%s has no access control list, so every user can open it; %s", home, fix)
	}
	for _, ace := range aces(dacl) {
		f := strings.Split(ace, ";")
		if len(f) < 6 {
			return fmt.Errorf("%s: unreadable access control entry %q", home, ace)
		}
		switch strings.ToUpper(f[0]) {
		case "D", "OD", "XD":
			continue
		}
		who := f[5]
		if canon(who) == canon(user) || trustedSIDs[strings.ToUpper(who)] || trustedSIDs[canon(who)] {
			continue
		}
		return fmt.Errorf("%s is accessible to other users (%s is allowed in); %s", home, named(who, sid), fix)
	}
	return nil
}

func named(s string, sid func(string) string) string {
	if r := sid(s); !strings.EqualFold(r, s) {
		return s + " = " + r
	}
	return s
}

func splitSDDL(sddl string) (owner, dacl string, hasDACL bool, err error) {
	parts := map[byte]string{}
	i := 0
	for i < len(sddl) {
		if i+1 >= len(sddl) || sddl[i+1] != ':' || !strings.ContainsRune("OGDS", rune(sddl[i])) {
			return "", "", false, fmt.Errorf("unexpected %q", sddl[i:])
		}
		tag := sddl[i]
		j := i + 2
		depth := 0
		for j < len(sddl) {
			c := sddl[j]
			if c == '(' {
				depth++
			} else if c == ')' {
				depth--
			} else if depth == 0 && j+1 < len(sddl) && sddl[j+1] == ':' && strings.ContainsRune("OGDS", rune(c)) {
				break
			}
			j++
		}
		parts[tag] = sddl[i+2 : j]
		i = j
	}
	dacl, hasDACL = parts['D']
	return parts['O'], dacl, hasDACL, nil
}

func aces(dacl string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(dacl); i++ {
		switch dacl[i] {
		case '(':
			if depth == 0 {
				start = i + 1
			}
			depth++
		case ')':
			depth--
			if depth == 0 {
				out = append(out, dacl[start:i])
			}
		}
	}
	if depth > 0 {
		out = append(out, dacl[start:])
	}
	return out
}
