package harness

import (
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func oddJSON(r *rand.Rand, depth int, space func() string) string {
	open, end := "{", "}"
	switch n := r.Intn(9); {
	case depth == 0 || n > 4:
		return []string{`"x"`, `1`, `1.0`, `null`, `true`, `"\u00e9<&"`, `"é"`, `9007199254740993`, `"a,]}"`}[r.Intn(9)]
	case n > 2:
		open, end = "[", "]"
	}
	var parts []string
	for range r.Intn(4) {
		key := ""
		if open == "{" { // few names, so that some repeat
			key = `"` + string(rune('a'+r.Intn(5))) + `"` + space() + ":" + space()
		}
		parts = append(parts, space()+key+oddJSON(r, depth-1, space)+space())
	}
	if len(parts) == 0 {
		parts = []string{space()}
	}
	return open + strings.Join(parts, ",") + end
}

func TestKeepLayoutGivesTheWantedValueForRandomDocuments(t *testing.T) {
	t.Parallel()
	for seed := range int64(20000) {
		r := rand.New(rand.NewSource(seed))
		spaces := []string{"", " ", "\n", "\r\n\t", "\n    "}
		space := func() string { return spaces[r.Intn(len(spaces))] }
		orig := space() + oddJSON(r, 4, space) + space()
		want := oddJSON(r, 4, func() string { return "" })
		if r.Intn(2) == 0 {
			want = strings.Replace(orig, `"x"`, `[1,{"z":2}]`, 1)
		}
		got := string(keepLayout([]byte(orig), []byte(want)))
		if !sameJSON([]byte(got), []byte(want)) || sameJSON([]byte(orig), []byte(want)) && got != orig {
			t.Fatalf("seed %d\norig %q\nwant %q\ngot  %q", seed, orig, want, got)
		}
	}
}

func TestKeepLayoutRemovesEveryCopyOfARepeatedKey(t *testing.T) {
	t.Parallel()
	const orig = "{\"b\" : 1,\r\n \"a\":1, \"c\":  2,\r\n \"a\":2}"
	if got, want := string(keepLayout([]byte(orig), []byte(`{"b":1,"c":2}`))), "{\"b\" : 1, \"c\":  2}"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestUninstallKeepsALargeNumberChangedAfterInstall(t *testing.T) {
	t.Parallel()
	o, _ := setup(t)
	p := hookPath("claude", o)
	writeHooks(t, p, `{"n":9007199254740992}`)
	if _, err := Install("claude", o); err != nil {
		t.Fatal(err)
	}
	writeHooks(t, p, strings.Replace(readString(t, p), "740992", "740993", 1))
	if _, err := Uninstall("claude", o); err != nil {
		t.Fatal(err)
	}
	if got := readString(t, p); got != `{"n":9007199254740993}` {
		t.Fatal(got)
	}
}

func TestPuttingBackAnEntryLeavesAFileThatHoldsNullAlone(t *testing.T) {
	t.Parallel()
	p := filepath.Join(t.TempDir(), "claude.json")
	if err := os.WriteFile(p, []byte("null"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := putBackCLIEntry("claude", &record{File: p, Prior: `{"command":"x"}`}); err == nil {
		t.Fatal("no error")
	}
	if got := readString(t, p); got != "null" {
		t.Fatal(got)
	}
}
