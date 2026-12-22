package web

import (
	"encoding/json"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestThePageMarksAnotherMachinesPersonThisMachineAndEdits(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("not run on Windows: the harness has not been tried there")
	}
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("A2P2_REQUIRE_NODE") != "" {
			t.Fatal("A2P2_REQUIRE_NODE is set and node is not on PATH")
		}
		t.Skip("node is not on PATH: the page script was not run (make web-js reports this too)")
	}
	src, err := os.ReadFile("static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	fn := regexp.MustCompile(`(?ms)^function authorMarks\([^)]*\) \{.*?^\}`).Find(src)
	if fn == nil {
		t.Fatal("app.js has no authorMarks")
	}
	type entry struct {
		From            string `json:"from,omitempty"`
		FromThisMachine bool   `json:"from_this_machine"`
		Edited          bool   `json:"edited,omitempty"`
		ChangedBy       string `json:"changed_by,omitempty"`
		IDShared        bool   `json:"id_shared,omitempty"`
	}
	cases := []struct {
		e    entry
		want []string
	}{
		{entry{From: "human@1a2b3c4d"}, []string{"another machine's person, not you"}},
		{entry{From: "HUMAN@1a2b3c4d"}, []string{"another machine's person, not you"}},
		{entry{From: "human@f4bd4652", FromThisMachine: true}, []string{"this machine's person"}},
		{entry{From: "Human@f4bd4652", FromThisMachine: true}, []string{"this machine, not its person"}},
		{entry{From: "bot@f4bd4652", FromThisMachine: true}, []string{"this machine"}},
		{entry{From: "human@f4bd4652", FromThisMachine: true, Edited: true, ChangedBy: "bot@f4bd4652"}, []string{"this machine", "edited", "changed by bot@f4bd4652"}},
		{entry{From: "bot@1a2b3c4d"}, []string{}},
		{entry{From: "bot@1a2b3c4d", Edited: true}, []string{"edited"}},
		{entry{From: "human@1a2b3c4d", Edited: true}, []string{"another machine's person, not you", "edited"}},
		{entry{From: "bot@" + strings.Repeat("1a", 32), IDShared: true}, []string{"id written in full: short id shared"}},
	}
	in := []entry{}
	for _, c := range cases {
		in = append(in, c.e)
	}
	arg, _ := json.Marshal(in)
	script := "const escapeDisplay = String;\n" + string(fn) + "\nprocess.stdout.write(JSON.stringify(JSON.parse(process.argv[1]).flatMap(m => [authorMarks(m), authorMarks(m, false)])));"
	out, err := exec.Command(nodeBin, "-e", script, string(arg)).Output()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got [][]string
	if err := json.Unmarshal(out, &got); err != nil || len(got) != 2*len(cases) {
		t.Fatalf("output %q: %v", out, err)
	}
	for i, c := range cases {
		if g := got[2*i]; !slices.Equal(g, c.want) {
			t.Errorf("%+v: marks %q, want %q", c.e, g, c.want)
		}

		wantCard := c.want
		if len(wantCard) > 0 && wantCard[0] == "this machine" {
			wantCard = wantCard[1:]
		}
		if g := got[2*i+1]; !slices.Equal(g, wantCard) {
			t.Errorf("%+v: card marks %q, want %q", c.e, g, wantCard)
		}
	}

	for _, use := range []string{`for (const k of authorMarks(m)) meta.append(el("span", "mark", k));`, `const marks = authorMarks(m, false);`,
		`for (const k of authorMarks(n)) line.append(" ", el("span", "mark", k));`} {
		if !regexp.MustCompile(regexp.QuoteMeta(use)).Match(src) {
			t.Errorf("app.js no longer draws the marks with %q", use)
		}
	}
}
