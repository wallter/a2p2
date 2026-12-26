package harness

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// commented are settings as a person writes them, by harness.
var commented = map[string][]string{
	"opencode": {
		"// my note\n{\n  \"theme\": \"dark\", // the dark one\n  \"mcp\": {\n    \"servers\": {\n      \"other\": {\"command\": [\"x\"]}, // keep\n    },\n  },\n}\n",
		"{\n  /* none yet */\n  \"mcp\": {\n    // add servers here\n  }\n}\n",
		"{\n  \"mcp\": {\"servers\": {\n    \"other\": {\"command\": [\"x\"]} // last\n  }}\n}\n",
		"{ // mine\n}\n",
		"{\r\n  \"a\": 1,\r\n  // tail\r\n}\r\n",
		"{\n  \"a\": [1, 2,],\n}",
	},
	"pi": {
		"{\n  // servers\n  \"mcpServers\": {\n    \"other\": {\"command\": \"x\"},\n  },\n}\n",
		"{\n  \"mcpServers\": {\n    /* none yet */\n  }\n}\n",
	},
}

func TestInstallEditsACommentedSettingsFileInPlaceAndUninstallRestoresIt(t *testing.T) {
	for name, bodies := range commented {
		for _, body := range bodies {
			o, _ := setup(t)
			p := adapterPath(t, name, o)
			writeFile(t, p, body)
			rep, err := Install(name, o)
			if err != nil {
				t.Fatalf("%s %q: %v", name, body, err)
			}
			b := readString(t, p)
			_, was := scanJSONC([]byte(body))
			_, is := scanJSONC([]byte(b))
			if !reflect.DeepEqual(was, is) {
				t.Errorf("%s: comments %q are now %q in\n%s", name, was, is, b)
			}
			if found, command, err := adapters[name].find(o); !found || command != o.Binary || err != nil {
				t.Errorf("%s: find %v %q %v in\n%s\n%s", name, found, command, err, b, rep)
			}
			if _, err := Install(name, o); err != nil || readString(t, p) != b {
				t.Errorf("%s: a second install changed the file: %v", name, err)
			}
			if _, err := Uninstall(name, o); err != nil {
				t.Fatalf("%s %q: %v", name, body, err)
			}
			if got := readString(t, p); got != body {
				t.Errorf("%s: after uninstall %q, was %q", name, got, body)
			}
		}
	}
}

func TestUninstallAfterAnEditKeepsTheCommentsAndRemovesOnlyItsOwn(t *testing.T) {
	for name, bodies := range commented {
		for _, body := range bodies {
			o, _ := setup(t)
			p := adapterPath(t, name, o)
			writeFile(t, p, body)
			if _, err := Install(name, o); err != nil {
				t.Fatal(err)
			}
			edited := "// added later\n" + readString(t, p)
			writeFile(t, p, edited)
			if _, err := Uninstall(name, o); err != nil {
				t.Fatalf("%s %q: %v", name, body, err)
			}
			got := readString(t, p)
			_, was := scanJSONC([]byte(edited))
			_, is := scanJSONC([]byte(got))
			if !reflect.DeepEqual(was, is) || strings.Contains(got, "a2p2") {
				t.Errorf("%s %q:\n%s", name, body, got)
			}
		}
	}
}

func TestAnAppendedServerStandsAfterTheCommentOfTheLastOne(t *testing.T) {
	o, _ := setup(t)
	p := adapterPath(t, "pi", o)
	writeFile(t, p, "{\n  \"mcpServers\": {\n    \"other\": {\"command\": \"x\"} // mine\n  }\n}\n")
	if _, err := Install("pi", o); err != nil {
		t.Fatal(err)
	}
	want := "\"x\"}, // mine\n    \"a2p2\": {"
	if got := readString(t, p); !strings.Contains(got, want) {
		t.Errorf("%s", got)
	}
}

func TestASettingsFileThatCannotBeEditedIsNamedWithTheEntryToPaste(t *testing.T) {
	for name, bodies := range map[string][]string{
		"opencode": {"null", "{\n  \"mcp\": []\n}", "{ \"a\": }", "{\n  \"mcp\": {\"servers\": {\"a2p2\": [ // mine\n ]}}\n}"},
		"pi":       {"[1]", "{ /* open"},
	} {
		for _, body := range bodies {
			o, _ := setup(t)
			p := adapterPath(t, name, o)
			writeFile(t, p, body)
			_, err := Install(name, o)
			if err == nil {
				t.Errorf("%s %q: installed:\n%s", name, body, readString(t, p))
				continue
			}
			for _, part := range []string{p + ": ", `"a2p2": {`, "/opt/a2p2", "run: a2p2 install " + name} {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("%s %q: no %q in %v", name, body, part, err)
				}
			}
			if !errors.As(err, new(LinedError)) || strings.Contains(err.Error(), "<nil>") {
				t.Errorf("%s %q: %v", name, body, err)
			}
			if readString(t, p) != body {
				t.Errorf("%s %q: changed", name, body)
			}
		}
	}
}

func TestOpenCodeInstallWritesIntoTheOnlyFileThereIs(t *testing.T) {
	o, _ := setup(t)
	json := filepath.Join(o.HomeDir, ".config", "opencode", "opencode.json")
	jsonc := json + "c"
	writeFile(t, jsonc, "{\n  // mine\n}\n")
	if _, err := Install("opencode", o); err != nil {
		t.Fatal(err)
	}
	gone(t, json)
	if !strings.Contains(readString(t, jsonc), `"a2p2"`) {
		t.Fatal(readString(t, jsonc))
	}
	// A second file that comes later does not take the install away.
	writeFile(t, json, "{}")
	if _, err := Install("opencode", o); err != nil || readString(t, json) != "{}" {
		t.Fatalf("%v %s", err, readString(t, json))
	}
	if _, err := Uninstall("opencode", o); err != nil {
		t.Fatal(err)
	}
	if got := readString(t, jsonc); got != "{\n  // mine\n}\n" {
		t.Errorf("%q", got)
	}
}

func TestUninstallFollowsAnOpenCodeFileThatWasRenamed(t *testing.T) {
	o, _ := setup(t)
	json := filepath.Join(o.HomeDir, ".config", "opencode", "opencode.json")
	if _, err := Install("opencode", o); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(json, json+"c"); err != nil {
		t.Fatal(err)
	}
	if _, err := Uninstall("opencode", o); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(json + "c"); err == nil && strings.Contains(string(b), "a2p2") {
		t.Errorf("%s", b)
	}
}
