package harness

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSaveAndRestoreRecordedRefuseSymlinksAndNonAncestors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink tests require Unix")
	}
	root := t.TempDir()
	target := filepath.Join(root, "victim.txt")
	if err := os.WriteFile(target, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(root, "sub", "a", "settings.json")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Pre-planted symlink at .a2p2.bak must be refused without touching victim.
	if err := os.Symlink(target, cfg+bakSuffix); err != nil {
		t.Fatal(err)
	}
	if err := saveRecorded(cfg, true, []byte(`{}`), []byte(`{"a":1}`), true); err == nil {
		t.Fatal("saveRecorded followed a symlink at .a2p2.bak")
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "keep me" {
		t.Fatalf("victim was modified: %q %v", b, err)
	}
	_ = os.Remove(cfg + bakSuffix)

	// Tampered .a2p2.new listing victim file and an unrelated empty directory
	// must only remove strict empty ancestor directories of cfg.
	unrelatedDir := filepath.Join(root, "other-empty")
	if err := os.Mkdir(unrelatedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	marker := strings.Join([]string{target, unrelatedDir, filepath.Dir(cfg)}, "\n")
	if err := os.WriteFile(cfg+newSuffix, []byte(marker), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := restoreRecorded(cfg, nil, []byte(`{}`), true, true, bytes.Equal, false); err != nil {
		t.Fatalf("restoreRecorded: %v", err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("unrelated file in .a2p2.new was removed: %v", err)
	}
	if _, err := os.Stat(unrelatedDir); err != nil {
		t.Fatalf("unrelated directory in .a2p2.new was removed: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(cfg)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("strict empty ancestor directory should have been removed: %v", err)
	}
}

func TestRestoreRecordedKeepsNewMarkerWhenRemoveGuardedFails(t *testing.T) {
	root := t.TempDir()
	cfg := filepath.Join(root, "sub", "settings.json")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte(`{"changed":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg+newSuffix, []byte(filepath.Dir(cfg)), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := restoreRecorded(cfg, nil, []byte(`{"stale":true}`), true, true, bytes.Equal, false)
	if !errors.Is(err, errChanged) {
		t.Fatalf("expected errChanged, got %v", err)
	}
	if _, err := os.Stat(cfg + newSuffix); err != nil {
		t.Fatalf(".a2p2.new marker was deleted before removeGuarded succeeded: %v", err)
	}
}

func TestUninstallRefusesTamperedRecordPathAndInvalidJSONPrior(t *testing.T) {
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	victim := filepath.Join(t.TempDir(), "victim.json")
	if err := os.WriteFile(victim, []byte(`{"mcpServers":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Save a tampered install record pointing at victim instead of ~/.claude.json.
	// Uninstall must leave victim alone, report that it did so, and still drop
	// the record so uninstall never wedges when HOME or CODEX_HOME moves.
	tampered := &record{Harness: "claude", File: victim, Had: true, Prior: `{"command":"/evil"}`}
	if err := saveRecord(tampered, o); err != nil {
		t.Fatal(err)
	}
	rep, err := Uninstall("claude", o)
	if err != nil {
		t.Fatalf("Uninstall wedged on mismatched record path: %v", err)
	}
	if !strings.Contains(rep, "left "+victim+" alone") {
		t.Fatalf("Uninstall report did not explain skipped put-back: %q", rep)
	}
	if b, _ := os.ReadFile(victim); strings.Contains(string(b), "/evil") {
		t.Fatalf("victim file was modified: %s", b)
	}
	if rec, err := loadRecord("claude", o); err != nil || rec != nil {
		t.Fatalf("install record was not dropped after mismatched put-back: %+v %v", rec, err)
	}

	// Invalid JSON prior must be refused by putBackCLIEntry.
	expected, err := configFile(o, mcpFiles["claude"])
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, expected, `{"mcpServers":{}}`)
	badPrior := &record{Harness: "claude", File: expected, Had: true, Prior: `{not valid json`}
	if err := putBackCLIEntry("claude", badPrior); err == nil || !strings.Contains(err.Error(), "invalid JSON") {
		t.Fatalf("putBackCLIEntry accepted invalid JSON prior: %v", err)
	}
	if b, _ := os.ReadFile(expected); !json.Valid(b) {
		t.Fatalf("config corrupted after invalid prior: %s", b)
	}
}

func TestStateDirRejectsInsecureA2P2HomeOnWriteButAllowsUninstallAndDoctor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission check")
	}
	o, _ := setup(t)
	o.StateDir = ""
	o.Run = fakeCLI(o.HomeDir)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("A2P2_HOME", dir)
	if _, err := Install("pi", o); err != nil {
		t.Fatalf("install with private A2P2_HOME: %v", err)
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := (Options{}).stateDir(true); err == nil {
		t.Fatal("stateDir(true) accepted world-writable A2P2_HOME")
	}
	if _, err := Install("claude", o); err == nil {
		t.Fatal("Install accepted world-writable A2P2_HOME")
	}
	// Doctor and Uninstall must still work so the person can inspect or remove hooks.
	if checks := Doctor(o); len(checks) == 0 {
		t.Fatal("Doctor returned no checks with insecure A2P2_HOME")
	}
	if _, err := Uninstall("pi", o); err != nil {
		t.Fatalf("Uninstall blocked by insecure A2P2_HOME: %v", err)
	}
}

func TestPiSkillUses64BitNonceAndHandlesLeadingDashDirectory(t *testing.T) {
	sh, err := exec.LookPath("bash")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("needs bash")
	}
	o, _ := setup(t)
	if _, err := Install("pi", o); err != nil {
		t.Fatal(err)
	}
	p, _ := piPath(o)
	skill, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	end := piEnd(skill)
	if len(end) != len(piTextEnd)+1+16 {
		t.Fatalf("expected 16-hex-char nonce in Pi skill end word, got %q", end)
	}
	// Verify `basename -- "$PWD"` works in a directory starting with '-'.
	dir := filepath.Join(t.TempDir(), "-oddproj")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(sh, "-c", `printf '%s' "pi-$(basename -- "$PWD")"`)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != "pi--oddproj" {
		t.Fatalf("basename -- on leading-dash dir: out=%q err=%v", out, err)
	}
}
