package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func SaveConfig(home string, c Config) error {
	b, _ := json.MarshalIndent(c, "", "  ")
	return os.WriteFile(filepath.Join(home, "config.json"), append(b, '\n'), 0o600)
}

func TestAnUnknownConfigKeyIsWarnedAbout(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	body := `{"name":"a","UI":"127.0.0.1:0","advertise":["192.0.2.1:7423"],"listen":"0.0.0.0:7423","colour":"red"}`
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := LoadConfig(home)
	if err != nil || c.Name != "a" || c.UI != "127.0.0.1:0" || !slices.Equal(c.Advertise, []string{"192.0.2.1:7423"}) {
		t.Fatalf("config %+v %v", c, err)
	}
	w := ConfigWarnings(home)
	if len(w) != 2 || !strings.Contains(strings.Join(w, "\n"), `"listen", which a2p2 does not read; it is ignored`) ||
		!strings.Contains(strings.Join(w, "\n"), `"colour", which a2p2 does not read`) {
		t.Fatalf("warnings %q", w)
	}
	if err := SaveConfig(home, Config{Name: "a", UI: "127.0.0.1:0", Advertise: []string{"192.0.2.1:7423"}}); err != nil {
		t.Fatal(err)
	}
	if w := ConfigWarnings(home); len(w) != 0 {
		t.Fatalf("warnings for keys a2p2 reads: %q", w)
	}
}

func TestRemovedStatusStaleKeyWarnsWithoutFailingStartup(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"status_stale":"90s"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(home); err != nil {
		t.Fatalf("removed status_stale key should not fail LoadConfig: %v", err)
	}
	if w := ConfigWarnings(home); len(w) != 1 || !strings.Contains(w[0], "status_stale") {
		t.Fatalf("expected warning for removed status_stale key, got %q", w)
	}
}

func TestTheSecretsKeyAcceptsOffAndOnAndRefusesAnythingElse(t *testing.T) {
	for body, want := range map[string]bool{`{}`: false, `{"secrets":""}`: false, `{"secrets":"off"}`: false, `{"secrets":"on"}`: true} {
		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := LoadConfig(home)
		if err != nil || c.SecretsEnabled() != want {
			t.Fatalf("%s: %+v %v", body, c, err)
		}
		if w := ConfigWarnings(home); len(w) != 0 {
			t.Fatalf("%s: warnings %q", body, w)
		}
	}
	for _, v := range []string{`"yes"`, `"ON"`, `true`, `null`} {
		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"secrets":`+v+`}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadConfig(home); err == nil || !strings.Contains(err.Error(), "secrets") {
			t.Fatalf("%s: %v", v, err)
		}
	}
	home := t.TempDir()
	_ = os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"secrets":"maybe"}`), 0o600)
	if _, err := LoadConfig(home); err == nil || !strings.Contains(err.Error(), `use "off" or "on"`) {
		t.Fatalf("message: %v", err)
	}
}
