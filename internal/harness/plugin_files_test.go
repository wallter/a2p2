package harness

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAFailedPiInstallLeavesTheSkillAndItsRecord(t *testing.T) {
	o, _ := setup(t)
	skill, _ := piFile(o, "skills", "a2p2", "SKILL.md")
	extension, _ := piFile(o, "extensions", "a2p2.js")
	writeFile(t, skill, "<!-- "+pluginMark+" -->\n")
	writeFile(t, extension, "mine")
	if err := saveRecord(&record{Harness: "pi", File: skill}, o); err != nil {
		t.Fatal(err)
	}
	if _, err := Install("pi", o); err == nil {
		t.Fatal("installed over the person's extension")
	}
	if _, err := os.Stat(skill); err != nil {
		t.Error("the skill is gone:", err)
	}
	if rec, err := loadRecord("pi", o); err != nil || rec == nil || rec.File != skill {
		t.Errorf("the record is %+v (%v)", rec, err)
	}
	if err := os.Remove(extension); err != nil {
		t.Fatal(err)
	}
	if _, err := Install("pi", o); err != nil {
		t.Fatal(err)
	}
	if rec, _ := loadRecord("pi", o); rec == nil || rec.File != adapterPath(t, "pi", o) {
		t.Errorf("the record is %+v", rec)
	}
	gone(t, skill, filepath.Dir(skill))
}

func TestHermesPluginsEnabledWithATrailingCommaStaysValid(t *testing.T) {
	for body, want := range map[string]string{
		"plugins:\n  enabled: [one,]\n":         "plugins:\n  enabled: [one, a2p2]\n",
		"plugins:\n  enabled: [one, 'two', ]\n": "plugins:\n  enabled: [one, 'two', a2p2]\n",
		"plugins:\n  enabled: [one,,two]\n":     "plugins:\n  enabled: [one,,two]\n", // no YAML: left to the person
	} {
		if on, err := hermesEnable([]byte(body)); err != nil || string(on) != want {
			t.Errorf("%q: %v\n%s", body, err, on)
		}
	}
	off, err := hermesDisable([]byte("plugins:\n  enabled: [one, a2p2, ]\n"))
	if err != nil || string(off) != "plugins:\n  enabled: [one, ]\n" {
		t.Errorf("%v\n%s", err, off)
	}
}

func TestUninstallRemovesOnlyItsOwnBytecode(t *testing.T) {
	o, _ := setup(t)
	if _, err := Install("hermes", o); err != nil {
		t.Fatal(err)
	}
	dir, _ := hermesDir(o)
	plugins := filepath.Join(dir, "plugins")
	own := filepath.Join(plugins, "a2p2", "__pycache__", "__init__.cpython-313.pyc")
	kept := []string{
		filepath.Join(plugins, "a2p2", "helper.py"),
		filepath.Join(plugins, "a2p2", "__pycache__", "helper.cpython-313.pyc"),
		filepath.Join(plugins, "__pycache__", "other.cpython-313.pyc"),
	}
	for _, p := range append(kept, own) {
		writeFile(t, p, "x")
	}
	if _, err := Uninstall("hermes", o); err != nil {
		t.Fatal(err)
	}
	gone(t, own, filepath.Join(plugins, "a2p2", "__init__.py"))
	for _, p := range kept {
		if _, err := os.Stat(p); err != nil {
			t.Error(err)
		}
	}
}

func TestUninstallLeavesNoFolderOfThePluginBehind(t *testing.T) {
	o, _ := setup(t)
	if _, err := Install("hermes", o); err != nil {
		t.Fatal(err)
	}
	dir, _ := hermesDir(o)
	writeFile(t, filepath.Join(dir, "plugins", "a2p2", "__pycache__", "__init__.cpython-313.pyc"), "x")
	if _, err := Uninstall("hermes", o); err != nil {
		t.Fatal(err)
	}
	gone(t, filepath.Join(dir, "plugins"))
}
