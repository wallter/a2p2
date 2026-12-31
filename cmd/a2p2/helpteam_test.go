package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/wallter/a2p2/recipes"
)

func TestHelpTeamListsEveryFormationWithOneLine(t *testing.T) {
	var out strings.Builder
	if err := helpTeam(&out, nil); err != nil {
		t.Fatal(err)
	}
	files, err := recipes.Formations.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != len(formations) {
		t.Fatalf("%d texts are embedded, %d are listed", len(files), len(formations))
	}
	for _, name := range formations {
		if !strings.Contains(out.String(), "\n  "+name+" ") {
			t.Errorf("the list has no line for %s:\n%s", name, out.String())
		}
	}
	if !strings.Contains(out.String(), "Use it when a job splits into parts that do not share files.\n") ||
		!strings.Contains(out.String(), "Use it for one check with a small context window.\n") {
		t.Errorf("the line is not the first sentence of the text:\n%s", out.String())
	}
}

func TestHelpTeamPrintsATextWithLinksThatWorkOutsideTheRepository(t *testing.T) {
	for _, name := range formations {
		var out strings.Builder
		if err := helpTeam(&out, []string{name}); err != nil {
			t.Fatal(err)
		}
		if got := out.String(); !strings.HasPrefix(got, "# ") || strings.Contains(got, "](") {
			t.Errorf("%s: want the text without Markdown links:\n%s", name, got)
		}
	}
	var out strings.Builder
	if err := helpTeam(&out, []string{"lead-and-workers"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"reviewer (a2p2 help team build-and-review)", "one at a time (https://github.com/wallter/a2p2/blob/main/recipes/one-at-a-time.md)"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("lead-and-workers lacks %q", want)
		}
	}
}

func TestHelpTeamPrintsTheSmallWorkerRecipeFromTheLeadGuide(t *testing.T) {
	var out strings.Builder
	if err := helpTeam(&out, []string{"lead-and-workers"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "(a2p2 help team small-worker)") {
		t.Fatal("lead guide does not point to the worker instructions")
	}
	out.Reset()
	if err := helpTeam(&out, []string{"small-worker"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"mcp --name checker --lead coordinator", "max_bytes=4096", "too_large", "reply_to"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("small-worker lacks %q", want)
		}
	}
}

func TestHelpTeamRefusesAnUnknownNameAndNamesTheOthers(t *testing.T) {
	_, err := runTop(t, "help", "team", "swarm")
	if !errors.Is(err, errUsage) || !strings.Contains(err.Error(), "council") {
		t.Fatalf("help team swarm: %v", err)
	}
	if !strings.Contains(helpFor(nil), "a2p2 help team") {
		t.Error("the short help does not name a2p2 help team")
	}
}
