package harness

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// realPathOf resolves the directories of p, as the writers do for a
// symlinked temporary directory (macOS's /var).
func realPathOf(p string) string {
	if d, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
		return filepath.Join(d, filepath.Base(p))
	}
	return p
}

// target is the file a2p2 edits for a harness, other than the CLI's own.
func target(t *testing.T, name string, o Options) string {
	if _, ok := adapters[name]; ok {
		return adapterPath(t, name, o)
	}
	return hookPath(name, o)
}

// guardSetup is a home with the harness's own file present (Pi's skill is
// a2p2's, so it starts missing) and a fake harness CLI.
func guardSetup(t *testing.T, name string) Options {
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	if _, ok := adapters[name]; ok {
		seedFile(t, name, o)
	} else {
		seed(t, name, o)
	}
	return o
}

// onCheckOf calls f the first time a guarded write checks path.
func onCheckOf(t *testing.T, path string, f func()) (checked func() int) {
	n := 0
	beforeCheck = func(p string) {
		if realPathOf(p) != realPathOf(path) {
			return
		}
		if n++; n == 1 && f != nil {
			f()
		}
	}
	t.Cleanup(func() { beforeCheck = func(string) {} })
	return func() int { return n }
}

const theirs = "{\"theirs\": true}\n"

// J1: every file a2p2 edits for a harness, the hook files and the three
// adapters' files, is read again just before the rename. An edit another
// program makes after a2p2 read the file is kept, install refuses with a
// message that names the file, and the backup a2p2 made for that write is
// taken back. Before, only Codex's config.toml was compared.
func TestAnEditMadeJustBeforeInstallWritesIsKeptForEveryHarness(t *testing.T) {
	for _, name := range Names {
		t.Run(name, func(t *testing.T) {
			o := guardSetup(t, name)
			p := target(t, name, o)
			onCheckOf(t, p, func() { writeFile(t, p, theirs) })
			_, err := Install(name, o)
			// A hook file is written at its resolved path (hookFile.realPath),
			// so the message may name it so: /private/var for /var on macOS,
			// and on Windows the long name for a short one (RUNNER~1).
			named := strings.Contains(err.Error(), p) || strings.Contains(err.Error(), realPathOf(p))
			if !errors.Is(err, errChanged) || !named || !strings.Contains(err.Error(), "left it as it is") {
				t.Fatalf("install: %v", err)
			}
			if b, _ := os.ReadFile(p); string(b) != theirs {
				t.Fatalf("the other edit was lost:\n%s", b)
			}
			for _, m := range []string{bakSuffix, newSuffix} {
				if _, err := os.Stat(p + m); err == nil {
					t.Errorf("%s left behind after a refused write", m)
				}
			}
		})
	}
}

// J1: the same for uninstall, which writes or removes the file.
func TestAnEditMadeJustBeforeUninstallWritesIsKeptForEveryHarness(t *testing.T) {
	for _, name := range Names {
		t.Run(name, func(t *testing.T) {
			o := guardSetup(t, name)
			if _, err := Install(name, o); err != nil {
				t.Fatal(err)
			}
			p := target(t, name, o)
			onCheckOf(t, p, func() { writeFile(t, p, theirs) })
			if _, err := Uninstall(name, o); !errors.Is(err, errChanged) {
				t.Fatalf("uninstall: %v", err)
			}
			if b, _ := os.ReadFile(p); string(b) != theirs {
				t.Fatalf("the other edit was lost:\n%s", b)
			}
		})
	}
}

// J1, the honest case: with nothing else editing the files, every install
// and uninstall writes, and each write to the harness's file was compared
// just before its rename.
func TestEveryConfigWriteIsComparedJustBeforeItsRename(t *testing.T) {
	for _, name := range Names {
		t.Run(name, func(t *testing.T) {
			o := guardSetup(t, name)
			p := target(t, name, o)
			checked := onCheckOf(t, p, nil)
			if _, err := Install(name, o); err != nil {
				t.Fatal(err)
			}
			if checked() == 0 {
				t.Fatal("install wrote without comparing")
			}
			b, _ := os.ReadFile(p)
			if !strings.Contains(string(b), "a2p2") {
				t.Fatalf("install did not write:\n%s", b)
			}
			n := checked()
			if _, err := Uninstall(name, o); err != nil {
				t.Fatal(err)
			}
			if checked() == n {
				t.Fatal("uninstall wrote without comparing")
			}
		})
	}
}

// J1: putting back the person's own entry named a2p2 in a file the
// harness CLI owns is guarded too.
func TestPuttingBackTheEntryKeepsAnEditMadeJustBefore(t *testing.T) {
	for _, name := range []string{"claude", "codex"} {
		t.Run(name, func(t *testing.T) {
			o, _ := setup(t)
			p := filepath.Join(append([]string{o.HomeDir}, mcpFiles[name]...)...)
			body, prior := `{"mcpServers":{}}`, `{"command":"/mine"}`
			if name == "codex" {
				body, prior = "model = \"o3\"\n", codexTable+"\ncommand = \"/mine\"\n"
			}
			writeFile(t, p, body)
			r := &record{Harness: name, File: p, Had: true, Prior: prior}
			onCheckOf(t, p, func() { writeFile(t, p, theirs) })
			if err := putBackCLIEntry(name, r); !errors.Is(err, errChanged) {
				t.Fatalf("put back: %v", err)
			}
			if b, _ := os.ReadFile(p); string(b) != theirs {
				t.Fatalf("the other edit was lost:\n%s", b)
			}
			beforeCheck = func(string) {}
			writeFile(t, p, body)
			if err := putBackCLIEntry(name, r); err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(p); !strings.Contains(string(b), "/mine") {
				t.Fatalf("not put back:\n%s", b)
			}
		})
	}
}

// J2: for every harness, an install and its dry run write nothing that
// approves a tool, and the reports say so.
func TestNoHarnessIsApprovedAnyToolByDefault(t *testing.T) {
	for _, name := range Names {
		t.Run(name, func(t *testing.T) {
			for _, dry := range []bool{true, false} {
				o, _ := setup(t)
				o.Run, o.DryRun = fakeCLI(o.HomeDir), dry
				rep, err := Install(name, o)
				if err != nil {
					t.Fatal(err)
				}
				if name == "codex" && !strings.Contains(rep, "a2p2 approves none") {
					t.Fatalf("report: %s", rep)
				}
				if name == "opencode" && !strings.Contains(rep, "a2p2 approves none") {
					t.Fatalf("report: %s", rep)
				}
				for p, v := range tree(t, o.HomeDir) {
					if strings.HasSuffix(p, newSuffix) {
						continue // lists the directories install made, named after this test
					}
					for _, w := range []string{"approv", "allow", "permission", "trust"} {
						if strings.Contains(strings.ToLower(v), w) {
							t.Errorf("dry=%v: %s holds %q:\n%s", dry, p, w, v)
						}
					}
				}
			}
		})
	}
}

// I3. A fresh install may write the harness integration and its ownership
// marker. The portable skill, watcher and team recipes stay in the repo.
func TestInstallLeavesOptionalGuidanceOut(t *testing.T) {
	for _, name := range Names {
		t.Run(name, func(t *testing.T) {
			o, _ := setup(t)
			o.Run = fakeCLI(o.HomeDir)
			p := target(t, name, o)
			allowed := map[string]bool{p: true, p + newSuffix: true}
			if _, ok := adapters[name]; !ok {
				allowed[filepath.Join(append([]string{o.HomeDir}, mcpFiles[name]...)...)] = true
			}
			for _, dry := range []bool{true, false} {
				o.DryRun = dry
				if _, err := Install(name, o); err != nil {
					t.Fatal(err)
				}
				for rel, v := range tree(t, o.HomeDir) {
					if strings.HasPrefix(v, "d") {
						continue
					}
					path := filepath.Join(o.HomeDir, rel)
					if dry || !allowed[path] {
						t.Errorf("dry=%v: unexpected file %s", dry, rel)
					}
					if strings.Contains(v, "recipes/") || strings.Contains(v, "watch.sh") {
						t.Errorf("dry=%v: %s refers to optional recipes", dry, rel)
					}
				}
			}
			if name == "pi" {
				if found, cmd, err := piFind(o); err != nil || !found || cmd != o.Binary {
					t.Fatalf("expected only the generated Pi CLI skill: found=%v, command=%q, err=%v", found, cmd, err)
				}
			}
		})
	}
}
