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

// codexWith is a config.toml with a2p2's table under header and the lines.
func codexWith(header string, lines ...string) string {
	return "model = \"o3\"\n\n" + header + "\ncommand = \"/opt/a2p2\"\n" + strings.Join(lines, "\n") + "\n"
}

// J1: revoking leaves the person's own default_tools_approval_mode alone
// in every spelling TOML allows, quoted, escaped or spaced, under a header
// in any spelling; only the lines a2p2 wrote go.
func TestCodexRevokeLeavesThePersonsOwnKeyInEverySpelling(t *testing.T) {
	for _, c := range []struct{ header, key string }{
		{codexTable, `"default_tools_approval_mode" = "prompt"`},
		{codexTable, `"default_tools_approval\u005fmode" = "prompt"`},
		{codexTable, `"\U00000064efault_tools_approval_mode"="prompt"`},
		{codexTable, `'default_tools_approval_mode'   =   'prompt'  # mine`},
		{`[mcp_servers."\u0061\u0032p2"]`, `default_tools_approval_mode = "prompt"`},
		{`[ "mcp_servers" . 'a2p2' ] # mine`, `"default_tools_approval_mode" = "pro\u006dpt"`},
	} {
		t.Run(c.key, func(t *testing.T) {
			o, _ := setup(t)
			path, _ := codexConfig(o)
			mine := codexWith(c.header, c.key)
			writeFile(t, path, mine)
			rep, err := setCodexApproval(o)
			if err != nil || strings.Contains(strings.Join(rep, "\n"), "removed the tool approval") {
				t.Fatalf("%v %q", err, rep)
			}
			if b, _ := os.ReadFile(path); string(b) != mine {
				t.Fatalf("config.toml changed:\n%s", b)
			}
			if _, ok := codexApprovalCheck(o); ok {
				t.Fatal("doctor reported the person's own key as a2p2's")
			}
		})
	}
}

// J1: the lines a2p2 wrote are found, and removed alone, under a header
// and keys in quoted or escaped spellings.
func TestCodexRevokeFindsTheApprovalUnderAHeaderInAnySpelling(t *testing.T) {
	o, _ := setup(t)
	path, _ := codexConfig(o)
	header := `[mcp_servers."\u00612p2"]`
	mine := "model = \"o3\"\n" + header + "\n\"command\" = \"/opt/a2p2\"\n'args' = [\"mcp\"]\n" +
		"[mcp_servers.a2p2.env]\nK = \"v\"\n"
	writeFile(t, path, strings.Replace(mine, header+"\n", header+"\n"+codexApproval+"\n", 1))
	if c, ok := codexApprovalCheck(o); !ok || !strings.Contains(c.Info, "an earlier a2p2 install") {
		t.Fatalf("doctor: %+v %v", c, ok)
	}
	if removed, err := revokeCodexApproval(o); err != nil || !removed {
		t.Fatalf("%v %v", removed, err)
	}
	if b := string(must(os.ReadFile(path))); b != mine {
		t.Fatalf("revoke left:\n%s", b)
	}
}

// J2: for every harness, an install and its dry run write nothing that
// approves a tool, and the reports say so; for Codex doctor has nothing
// to report.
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
				if name == "codex" {
					if c, ok := codexApprovalCheck(o); ok {
						t.Fatalf("doctor: %+v", c)
					}
				}
			}
		})
	}
}
