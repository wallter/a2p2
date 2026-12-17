package members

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
