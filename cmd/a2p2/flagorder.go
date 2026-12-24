package main

import (
	"flag"
	"strings"
)

// The order of flags and other arguments, and flags that may be repeated.

// permute moves the flags before the other arguments, so that they may stand
// anywhere. What follows -- stays as it is.
func permute(fs *flag.FlagSet, args []string) []string {
	args, _ = reorder(fs, args, nil)
	return args
}

// reorder is permute, with isText for a command whose last arguments are a
// text: it says of an argument that is no flag of the command whether it is
// part of the text. One that is not is returned as unknown.
func reorder(fs *flag.FlagSet, args []string, isText func(arg string, first bool) bool) (ordered []string, unknown string) {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if len(a) < 2 || a[0] != '-' {
			pos = append(pos, a)
			continue
		}
		name, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "=")
		f := fs.Lookup(name)
		if f == nil && isText != nil && name != "h" && name != "help" {
			if !isText(a, len(pos) == 0) {
				return nil, a
			}
			pos = append(pos, a)
			continue
		}
		flags = append(flags, a)
		if strings.Contains(a, "=") {
			continue
		}
		if f == nil {
			continue
		}
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			continue
		}
		if i+1 == len(args) {

			return flags, ""
		}
		i++
		flags = append(flags, args[i])
	}
	return append(append(flags, "--"), pos...), ""
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

// names is a repeatable flag that also takes several names with commas between.
type names struct{ multi }

func (n *names) Set(v string) error {
	for part := range strings.SplitSeq(v, ",") {
		n.multi = append(n.multi, strings.TrimSpace(part))
	}
	return nil
}
