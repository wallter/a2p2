package members

// sawAdminGrant reports whether entry e had seen an admin grant naming its
// author: some accepted admin entry targeting the author among e's
// ancestors (every one of which is accepted when e is decided). Whether
// the grant had effect does not matter here. A key that has seen no such
// grant, and is not the room's creator, is not an admin in anything it
// could claim to have seen, so its first entry, and so its whole chain,
// can have no effect (Machine rule 4). The check is made once per author
// chain and walks e's past only when a grant naming the author exists.
func (m *Machine) sawAdminGrant(e entry) bool {
	gs := m.grants[e.Author]
	if len(gs) == 0 {
		return false
	}
	want := map[string]bool{}
	for _, g := range gs {
		want[g] = true
	}
	seen := map[string]bool{}
	stack := append([]string(nil), e.Parents...)
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[id] {
			continue
		}
		if want[id] {
			return true
		}
		seen[id] = true
		stack = append(stack, m.set[id].Parents...)
	}
	return false
}
