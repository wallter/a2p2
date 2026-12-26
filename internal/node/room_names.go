package node

import (
	"github.com/wallter/a2p2/internal/display"
	"slices"
	"strconv"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

const (
	NameFromMachine = "machine"

	NameFromAdmin = "admin"

	NameFromHere = "here"
)

func nameFrom(q store.Request) string {
	switch {
	case q.Name == "" || q.Kind == store.RequestNetwork || q.Kind == store.RequestSendFiles:
		return ""
	case q.Seconds != "":
		return NameFromAdmin
	case !q.Deadline.IsZero():
		return NameFromMachine
	}
	return NameFromHere
}

func (r *Rooms) memberNames(room string) []MemberInfo {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.memberNamesLocked(room)
}

func (r *Rooms) memberNamesLocked(room string) []MemberInfo {
	if room == "" {
		return nil
	}
	rl, err := r.room(room)
	if err != nil {
		return nil
	}
	out := make([]MemberInfo, 0, len(rl.st.Members))
	for _, n := range rl.st.Members {
		out = append(out, MemberInfo{Node: n, Name: rl.cache[n].Name, Admin: slices.Contains(rl.st.Admins, n)})
	}
	return out
}

func recordedName(members []MemberInfo, node string) string {
	for _, mi := range members {
		if mi.Node == node {
			return mi.Name
		}
	}
	return ""
}

// membersNamed gives the members that name means: by their id or the start of
// it, or else by their name. What looks like an id is never taken for a name,
// since each computer chooses its own.
func membersNamed(members []string, names []MemberInfo, name string) (got []string) {
	lower := strings.ToLower(name)
	byID := len(name) >= MinMachinePrefix && strings.Trim(lower, "0123456789abcdef") == ""
	for _, m := range members {
		if byID && strings.HasPrefix(m, lower) || !byID && strings.EqualFold(recordedName(names, m), name) {
			got = append(got, m)
		}
	}
	return got
}

const maxSameName = 3

func machineNames(q store.Request, members []MemberInfo) string {
	recRaw := recordedName(members, q.Node)
	name, rec := display.EscapeDisplay(q.Name), display.EscapeDisplay(recRaw)
	if name != "" {
		name = display.Isolate(name)
	}
	if rec != "" {
		rec = display.Isolate(rec)
	}
	var parts []string
	switch {
	case q.Seconds == "" && name != "":
		parts = append(parts, name)
	case q.Seconds == "":
	case name == "" && rec != "":
		parts = append(parts, "recorded in the room as \""+rec+"\"")
	case name == "":
	case rec == "" || rec == name:
		parts = append(parts, "named \""+name+"\" by the admin who signed the first entry")
	default:
		parts = append(parts, "recorded in the room as \""+rec+"\"", "named \""+name+"\" by the admin who signed the first entry")
	}
	shown := func(n string) bool {
		return n != "" && (q.Name != "" && strings.EqualFold(n, q.Name) || q.Seconds != "" && recRaw != "" && strings.EqualFold(n, recRaw))
	}
	var same []string
	count := 0
	for _, mi := range members {
		if mi.Node != q.Node && shown(mi.Name) {
			if count++; len(same) < maxSameName {
				same = append(same, Fingerprint(mi.Node))
			}
		}
	}
	switch {
	case count == 1:
		parts = append(parts, "machine "+same[0]+" in the room has this name too")
	case count > 1:
		s := "machines " + strings.Join(same, ", ")
		if count > len(same) {
			s += " and " + strconv.Itoa(count-len(same)) + " more"
		}
		parts = append(parts, s+" in the room have this name too")
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, "; ") + ")"
}

func an(role string) string {
	if role == "admin" {
		return "an admin"
	}
	return "a " + role
}

func Fingerprint(node string) string {
	var b strings.Builder
	for i := 0; i < len(node); i += 4 {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(node[i:min(i+4, len(node))])
	}
	return b.String()
}

func short(node string) string { return core.ShortNode(node) }
