package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

// SaveConfig writes c as home/config.json, for tests.
func SaveConfig(home string, c Config) error {
	b, _ := json.MarshalIndent(c, "", "  ")
	return os.WriteFile(filepath.Join(home, "config.json"), append(b, '\n'), 0o600)
}

// A key config.json holds that a2p2 does not read is warned about, not
// ignored silently: every unknown one, naming the key, says it is
// ignored, and the keys a2p2 reads draw nothing.
func TestAnUnknownConfigKeyIsWarnedAbout(t *testing.T) {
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

func TestStatusStaleIsADurationWithADefaultAndIsChecked(t *testing.T) {
	home := t.TempDir()
	c, err := LoadConfig(home)
	if d, e := c.StatusStaleAfter(); err != nil || e != nil || d != node.DefaultStatusStale {
		t.Fatalf("default: %v %v %v", d, e, err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"status_stale":"90s"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err = LoadConfig(home)
	if d, _ := c.StatusStaleAfter(); err != nil || d != 90*time.Second {
		t.Fatalf("90s: %v %v", d, err)
	}
	if w := ConfigWarnings(home); len(w) != 0 {
		t.Fatalf("a key a2p2 reads is warned about: %q", w)
	}
	for _, bad := range []string{`""`, `null`, `"soon"`, `"0s"`, `"-5m"`, `"10"`} {
		if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"status_stale":`+bad+`}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadConfig(home); err == nil || !strings.Contains(err.Error(), "status_stale") {
			t.Fatalf("%s accepted: %v", bad, err)
		}
	}
}
