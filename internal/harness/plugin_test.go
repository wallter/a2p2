package harness

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/daemon"
)

// installPlugin installs into a throwaway home with a stand-in a2p2 that prints
// one line for each wait it opens, and logs its input, the answer and the end.
func installPlugin(t *testing.T, name string) (o Options, logged func() []string) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	o, _ = setup(t)
	o.Binary = filepath.Join(dir, `a "b"`, "a2p2")
	writeFile(t, o.Binary, "#!/bin/sh\nexec 3>&1 >> '"+log+"'\nread -r in\necho \"$* $in\"\nsleep 0.2\necho WAKE >&3\nread -r took && echo \"answer $took\"\ncat\necho closed\n")
	if err := os.Chmod(o.Binary, 0o755); err != nil {
		t.Fatal(err)
	}
	oldRoots, oldStop := tempRoots, stopAt
	tempRoots, stopAt = func() []string { return nil }, filepath.Dir(o.Binary)
	t.Cleanup(func() { tempRoots, stopAt = oldRoots, oldStop })
	if _, err := Install(name, o); err != nil {
		t.Fatal(err)
	}
	return o, func() []string {
		b, _ := os.ReadFile(log)
		return strings.Split(strings.TrimSpace(string(b)), "\n")
	}
}

// The plugins themselves, run by node and Python. The harness around them is a
// stand-in; docs/HARNESSES.md says what was run in the real ones.
func TestAPluginWakesOnlyTheIdleSessionThatIsOpenAndAnswers(t *testing.T) {
	for name, run := range map[string][]string{
		"opencode": {"node", "testdata/drive.mjs", "opencode", "plugins/a2p2/tui.js"},
		"pi":       {"node", "testdata/drive.mjs", "pi", "extensions/a2p2.js"},
		"hermes":   {"python3", "testdata/drive.py", "plugins/a2p2/__init__.py"},
	} {
		if _, err := exec.LookPath(run[0]); err != nil {
			if run[0] == "node" && os.Getenv("A2P2_REQUIRE_NODE") != "" {
				t.Fatal("A2P2_REQUIRE_NODE is set and node is not on PATH")
			}
			t.Logf("%s: not run: no %s", name, run[0])
			continue
		}
		o, logged := installPlugin(t, name)
		last := len(run) - 1
		file := filepath.Join(filepath.Dir(adapterPath(t, name, o)), run[last])
		if strings.HasSuffix(file, ".js") { // as the harnesses load it: an ES module
			writeFile(t, filepath.Join(filepath.Dir(file), "package.json"), `{"type":"module"}`)
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel() // after all installs
			out, err := exec.Command(run[0], append(run[1:last:last], file)...).Output()
			if err != nil {
				t.Fatalf("%s: %v\n%s\n%s", name, err, out, err.(*exec.ExitError).Stderr)
			}
			want := map[string]string{"start": "s1", "turn ended": "s1", "typed": "s1", "switched": "s2"}
			steps := 0
			for line := range strings.Lines(string(out)) {
				var got struct {
					Step string
					Said []struct {
						Text, To string
						Turn     bool
					}
				}
				if err := json.Unmarshal([]byte(line), &got); err != nil {
					t.Fatalf("%s: %q", name, line)
				}
				steps++
				if to := want[got.Step]; to == "" && len(got.Said) != 0 || to != "" && len(got.Said) != 1 {
					t.Errorf("%s, %s: %+v", name, got.Step, got.Said)
				}
				for _, s := range got.Said {
					if s.Text != "WAKE" || !s.Turn || s.To != want[got.Step] {
						t.Errorf("%s, %s: %+v", name, got.Step, s)
					}
				}
			}
			if steps < 7 {
				t.Errorf("%s: the run ended early:\n%s", name, out)
			}
			opened, closed, refused := 0, 0, 0
			for _, line := range logged() {
				args, in, isCall := strings.Cut(line, " {")
				switch {
				case line == "closed":
					closed++
				case line == "answer false":
					refused++
				case isCall:
					opened++
					w := ReadWakeCall([]byte("{" + in))
					if args != "hook --harness "+name+" --event Wake" || w.Session != "s1" && w.Session != "s2" || !strings.Contains(in, `"cwd"`) {
						t.Errorf("%s: called with %q", name, line)
					}
					if w.Mode != unknown { // no Hermes to ask here, and the others do not say
						t.Errorf("an unknown approval state is passed on as %q", w.Mode)
					}
				}
			}
			if opened == 0 || closed != opened || refused != 1 {
				t.Errorf("%s: %d waits, %d ended, %d refused wakes:\n%s", name, opened, closed, refused, strings.Join(logged(), "\n"))
			}
		})
	}
}

func TestInstallLeavesAPluginFileOfThePersonAlone(t *testing.T) {
	for _, name := range fileNames {
		o, _ := setup(t)
		path, err := adapters[name].pluginPath(adapters[name].plugin[0], o)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, path, "mine")
		if _, err := Install(name, o); err == nil || !strings.Contains(err.Error(), "was not written by a2p2") {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := os.Stat(adapterPath(t, name, o)); err == nil {
			t.Errorf("%s: the refusal came after the settings were written", name)
		}
	}
}

func TestDoctorSaysWhetherAPluginWakesTheSession(t *testing.T) {
	for _, name := range fileNames {
		o, _ := setup(t)
		if _, err := Install(name, o); err != nil {
			t.Fatal(err)
		}
		line := func(wake daemon.Wake) Check {
			o.Wake = wake
			return wakeLine(t, name, o)
		}
		if c := line(daemon.WakeAlways); !c.OK || !WakeInstalled(name, o) {
			t.Errorf("%s: %+v", name, c)
		}
		if c := line(daemon.WakeOff); c.OK || !strings.Contains(c.Info, `"off"`) {
			t.Errorf("%s: %+v", name, c)
		}
		if c := line(""); c.OK != (name == "hermes") || !c.OK && !strings.Contains(c.Fix, `"always"`) {
			t.Errorf("%s: %+v", name, c)
		}
		path, _ := adapters[name].pluginPath(adapters[name].plugin[0], o)
		writeFile(t, path, "// "+pluginMark)
		if c := line(daemon.WakeAlways); c.OK || WakeInstalled(name, o) || c.Fix != "a2p2 install "+name {
			t.Errorf("%s: changed file: %+v", name, c)
		}
	}
}

func TestOpenCodeServersOfBothFormsAreReplacedAndPutBack(t *testing.T) {
	for _, body := range []string{
		`{"mcp":{"a2p2":{"command":["old"]},"x":{"url":"u"}}}`,
		`{"mcp":{"servers":{"a2p2":{"command":["new"],"disabled":true}},"x":{"url":"u"}}}`,
		`{"mcp":{"a2p2":{"command":["old"]},"servers":{"a2p2":{"command":["new"]},"y":{"url":"v"}}}}`,
	} {
		had, prior, err := opencodeServers.prior([]byte(body))
		if err != nil || !had {
			t.Fatal(err)
		}
		o := Options{Binary: "/opt/a2p2"}
		on, err := opencodeServers.add([]byte(body), o)
		if err != nil || strings.Count(string(on), `"a2p2"`) != 1 || strings.Contains(string(on), "old") {
			t.Errorf("%v: %s", err, on)
		}
		if ok, cmd, err := opencodeServers.find(on, o); !ok || cmd != o.Binary || err != nil {
			t.Errorf("find: %v %q %v", ok, cmd, err)
		}
		off, _, err := opencodeServers.del(on)
		if err != nil {
			t.Fatal(err)
		}
		if back, err := opencodeServers.put(off, prior); err != nil || !sameJSON(back, []byte(body)) {
			t.Errorf("%v: %s, was %s", err, back, body)
		}
	}
	// A record from before D214 holds the entry alone.
	if back, err := opencodeServers.put(nil, `{"command":["old"]}`); err != nil || !sameJSON(back, []byte(`{"mcp":{"a2p2":{"command":["old"]}}}`)) {
		t.Errorf("%v: %s", err, back)
	}
	if _, err := opencodeServers.add([]byte(`{"mcp":[]}`), Options{}); err == nil {
		t.Error("an mcp that is a list was accepted")
	}
}

func TestHermesPluginsEnabledIsEditedInItsUsualForms(t *testing.T) {
	for body, want := range map[string]string{
		"a: 1\n":                            "a: 1\nplugins:\n  enabled: [a2p2]\n",
		"plugins:\n  enabled: []\n  x: 1\n": "plugins:\n  enabled: [a2p2]\n  x: 1\n",
		"plugins:\n  enabled: [one, 'two']\nb: 2\n":     "plugins:\n  enabled: [one, 'two', a2p2]\nb: 2\n",
		"plugins:\n  enabled:\n    - one\n  y: 2\n":     "plugins:\n  enabled:\n    - one\n    - a2p2\n  y: 2\n",
		"plugins:\n    enabled:\n    - one # c\nb: 2\n": "plugins:\n    enabled:\n    - one # c\n    - a2p2\nb: 2\n",
		"plugins:\n  disabled: [z]\n":                   "plugins:\n  enabled: [a2p2]\n  disabled: [z]\n",
		"plugins:\n  enabled: [a2p2]\n":                 "plugins:\n  enabled: [a2p2]\n",
		"plugins: {enabled: [one]}\n":                   "plugins: {enabled: [one]}\n", // left to the person
		"plugins:\n  enabled: [one] # c\n":              "plugins:\n  enabled: [one] # c\n",
	} {
		on, err := hermesEnable([]byte(body))
		if err != nil || string(on) != want {
			t.Errorf("%q: %v\n%s", body, err, on)
		}
		if string(on) == body {
			continue
		}
		if off, err := hermesDisable(on); err != nil || !hermesSame(off, []byte(body)) {
			t.Errorf("%q is %q after uninstall (%v)", body, off, err)
		}
	}
	o, _ := setup(t)
	writeFile(t, adapterPath(t, "hermes", o), "plugins: {enabled: [one]}\n")
	if rep, err := Install("hermes", o); err != nil || !strings.Contains(rep, hermesEnableByHand) {
		t.Errorf("%v\n%s", err, rep)
	}
	if c := wakeLine(t, "hermes", o); c.OK || c.Fix != hermesEnableByHand {
		t.Errorf("%+v", c)
	}
}

func TestInstallDropsThePiSkillOfAnEarlierVersion(t *testing.T) {
	o, _ := setup(t)
	skill, _ := piFile(o, "skills", "a2p2", "SKILL.md")
	writeFile(t, skill, "<!-- "+pluginMark+" -->\n")
	if err := saveRecord(&record{Harness: "pi", File: skill}, o); err != nil {
		t.Fatal(err)
	}
	if rep, err := Install("pi", o); err != nil || !strings.Contains(rep, "earlier a2p2") {
		t.Fatalf("%v\n%s", err, rep)
	}
	if _, err := os.Stat(filepath.Dir(skill)); err == nil {
		t.Error("the skill is still there")
	}
	if rep, err := Uninstall("pi", o); err != nil {
		t.Errorf("%v\n%s", err, rep)
	}
	writeFile(t, skill, "my own skill")
	if _, err := Install("pi", o); err != nil || readString(t, skill) != "my own skill" {
		t.Error("the person's own skill was touched", err)
	}
}
