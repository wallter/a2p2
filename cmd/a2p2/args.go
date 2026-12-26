// Reading the command line: flags anywhere, the flags -h prints, and what to
// say about a flag a command does not have.
package main

import (
	"flag"
	"fmt"
	"io"
	"regexp"
	"strings"
)

type flagSink struct{ msg string }

func (k *flagSink) Write(p []byte) (int, error) {
	if k.msg == "" {
		k.msg, _, _ = strings.Cut(strings.TrimSpace(string(p)), "\n")
	}
	return len(p), nil
}

type flagError string

func (e flagError) Error() string        { return string(e) }
func (e flagError) Is(target error) bool { return target == errUsage }

const textIsAnArgument = "there is no such flag: the text is the last argument (put -- before text that starts with a dash)"

const notFlagsGone = "there is no --not-from or --not-first: a message that starts with FYI wakes nobody, " +
	"and a2p2 level --as LABEL --room R none keeps a whole room out"

// oneDash finds the long flag that the flag package writes with one dash.
var oneDash = regexp.MustCompile(`^(flag needs an argument: |invalid (?:boolean )?value ".*" for (?:flag )?)-([a-z][a-z-]+)`)

// flagHints say what to run for a flag that agents guess.
var flagHints = map[string]string{
	"inbox -wait":      "there is no inbox --wait: a2p2 wait --as LABEL waits for new mail and prints it",
	"inbox -not-from":  notFlagsGone,
	"inbox -not-first": notFlagsGone,
	"wait -not-from":   notFlagsGone,
	"wait -not-first":  notFlagsGone,
	"inbox -unread":    "a2p2 inbox reads the unread messages already; leave --unread out",
	"history -last":    "give the number with -n N",
	"history -limit":   "give the number with -n N",
	"send -body":       textIsAnArgument,
	"send -message":    textIsAnArgument,
	"send -m":          textIsAnArgument,
	"reply -body":      textIsAnArgument,
	"reply -message":   textIsAnArgument,
	"reply -m":         textIsAnArgument,
}

func flagLine(name, msg string) string {
	if f, ok := strings.CutPrefix(msg, "flag provided but not defined: "); ok {
		if hint := flagHints[name+" "+f]; hint != "" {
			return hint
		}
		if len(f) > 2 {
			f = "-" + f // the flag package drops one; long flags are typed with two
		}
		msg = "unknown flag " + f
	}
	msg = oneDash.ReplaceAllString(msg, "${1}--${2}")
	return msg + "; a2p2 " + name + " -h lists its flags"
}

// printFlags lists a command's flags as the documents write them: --name. A
// flag without a text is one that is only still accepted.
func printFlags(w io.Writer, fs *flag.FlagSet) {
	fs.VisitAll(func(f *flag.Flag) {
		if f.Usage == "" {
			return
		}
		value, about := flag.UnquoteUsage(f)
		dash := "--"
		if len(f.Name) == 1 {
			dash = "-"
		}
		if value != "" {
			value = " " + value
		}
		if d := f.DefValue; d != "" && d != "0" && d != "false" {
			about += " (default " + d + ")"
		}
		fmt.Fprintf(w, "  %s%s%s\n    \t%s\n", dash, f.Name, value, about)
	})
}

// permute moves the flags before the other arguments, so that they may stand
// anywhere. What follows -- stays as it is.
func permute(fs *flag.FlagSet, args []string) []string {
	args, _ = reorder(fs, args, nil)
	return args
}

// verbOf takes the first word off the arguments of a command that has parts, such
// as a2p2 allow stop. It is empty if a flag comes first.
func verbOf(args []string) (verb string, rest []string) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return "", args
	}
	return args[0], args[1:]
}

// parseWords parses the flags of a command that takes at most so many words.
func (c *cmd) parseWords(args []string, most int) error {
	if err := c.fs.Parse(permute(c.fs, args)); err != nil {
		return errUsage
	}
	if c.fs.NArg() > most {
		return misused(c.helpName(), "a2p2 %s does not take %q", c.helpName(), c.fs.Arg(most))
	}
	return nil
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
