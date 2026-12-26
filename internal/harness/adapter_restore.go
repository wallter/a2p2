package harness

import "fmt"

// sameButOurs reports whether cur is orig, or what stays of it once a2p2's entry
// went in and out again: an empty list of servers goes with the entry.
func (a fileAdapter) sameButOurs(rec *record, o Options) func(orig, cur []byte) bool {
	return func(orig, cur []byte) bool {
		if a.same(orig, cur) {
			return true
		}
		b, err := a.add(orig, o)
		if err == nil {
			b, _, err = a.del(b)
		}
		if err == nil && rec.Had {
			b, err = a.put(b, rec.Prior)
		}
		return err == nil && a.same(b, cur)
	}
}

// cleanOthers takes the entry out of the settings files beside path, where it
// runs a2p2. The harness would go on using it.
func (a fileAdapter) cleanOthers(path string, o Options) (rep []string, err error) {
	if a.also == nil {
		return nil, nil
	}
	files, err := a.also(o)
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		if !mentionsA2p2(file) {
			continue
		}
		if file, err = resolve(file); err != nil {
			return nil, err
		}
		if file == path {
			continue
		}
		cur, existed, err := readMaybe(file)
		if err != nil {
			return nil, err
		}
		found, command, err := a.in(cur, o)
		if !found && err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		if !found {
			continue
		}
		if !isA2p2(command) {
			rep = append(rep, "kept the entry named a2p2 in "+file+": it does not run a2p2")
			continue
		}
		b, _, err := a.del(cur)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		rep = append(rep, prefixed(o.DryRun, "remove MCP server from "+file))
		if !o.DryRun {
			if err := writeGuarded(file, b, cur, existed); err != nil {
				return nil, err
			}
		}
		more, err := restoreRecorded(file, b, b, true, a.empty(b), a.sameButOurs(&record{}, o), o.DryRun)
		if err != nil {
			return nil, err
		}
		rep = append(rep, more...)
	}
	return rep, nil
}
