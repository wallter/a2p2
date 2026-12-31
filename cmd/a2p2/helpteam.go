// a2p2 help team: the formations of agents, printed from recipes/.

package main

import (
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/wallter/a2p2/recipes"
)

// formations in the order `a2p2 help team` lists them.
var formations = []string{"lead-and-workers", "small-worker", "task-room", "build-and-review", "handoff", "council", "relay", "on-call", "person-decisions"}

var mdLink = regexp.MustCompile(`\[([^\]]+)\]\(([^)]+)\)`)

func helpTeam(w io.Writer, args []string) error {
	if len(args) == 1 && slices.Contains(formations, args[0]) {
		text, err := recipes.Formations.ReadFile(args[0] + ".md")
		if err != nil {
			return err
		}
		_, err = io.WriteString(w, mdLink.ReplaceAllStringFunc(string(text), plainLink))
		return err
	}
	if len(args) > 0 {
		return usagef("no formation %q; a2p2 help team takes one of %s", strings.Join(args, " "), strings.Join(formations, ", "))
	}
	list := "How agents work together. a2p2 help team NAME prints one:\n\n"
	for _, name := range formations {
		text, err := recipes.Formations.ReadFile(name + ".md")
		if err != nil {
			return err
		}
		// The line is the first sentence after the title.
		_, body, _ := strings.Cut(string(text), "\n\n")
		body, _, _ = strings.Cut(body, "\n\n")
		first, _, more := strings.Cut(strings.ReplaceAll(body, "\n", " "), ". ")
		if more {
			first += "."
		}
		list += fmt.Sprintf("  %-17s %s\n", name, first)
	}
	_, err := io.WriteString(w, list)
	return err
}

// plainLink turns a Markdown link into words a reader of the terminal can
// follow: the command for a formation, the web address for any other file.
func plainLink(link string) string {
	m := mdLink.FindStringSubmatch(link)
	words, target := m[1], m[2]
	if name, ok := strings.CutSuffix(target, ".md"); ok && slices.Contains(formations, name) {
		return words + " (a2p2 help team " + name + ")"
	}
	if !strings.Contains(target, "://") {
		target = "https://github.com/wallter/a2p2/blob/main/" + path.Join("recipes", target)
	}
	return words + " (" + target + ")"
}
