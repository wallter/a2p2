package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/daemon"
)

func TestAgyAsksForPermissionOnlyIfItsCommandLineAndSettingsSaySo(t *testing.T) {
	for _, x := range []struct{ args, settings, want string }{
		{"agy", "", asks},
		{"/home/x/.local/bin/agy --continue --model=m --mode plan", `{"model":"m"}`, asks},
		{"agy --mode auto -c", "", unknown},
		{"agy --mode=auto", "", unknown},
		{"agy", `{"toolPermission":"strict"}`, asks},
		{"agy", `{"toolPermission":"always-proceed"}`, bypass},
		{"agy -c --dangerously-skip-permissions", "", bypass},
		{"agy --dangerously-skip-permissions --settings x.json", "", bypass},
		{"agy", `{"toolPermission":"a new one"}`, unknown},
		{"agy", `{"toolPermission":`, unknown},
		{"agy --settings {}", "", unknown},
		{"agy --remote-agent", "", unknown},
		{"agy server run", "", unknown}, // of several sessions, whose flags are not here
		{"node /x/other.js", "", unknown},
		{"", "", unknown}, // ps failed
	} {
		o, _ := setup(t)
		if x.settings != "" {
			writeFile(t, filepath.Join(o.HomeDir, ".gemini", "antigravity-cli", "settings.json"), x.settings)
		}
		line := func(pid int) (int, string) {
			if pid == 9 {
				return 8, "sh -c a2p2 hook"
			}
			return 1, x.args
		}
		if got := agyMode(9, line, o); got != x.want {
			t.Errorf("%q with %q: %q, want %q", x.args, x.settings, got, x.want)
		}
	}
	if parent, args := processLine(os.Getpid()); parent != os.Getppid() || args == "" {
		t.Errorf("%d %q", parent, args)
	}
}

func TestDoctorAndTheNoteSayWhyAgyIsNotWoken(t *testing.T) {
	o, _ := setup(t)
	o.Run = fakeCLI(o.HomeDir)
	if _, err := Install("agy", o); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(o.HomeDir, ".gemini", "antigravity-cli", "settings.json")
	for body, says := range map[string]string{
		`{}`: "whoami in the session", `{"toolPermission":"always-proceed"}`: "without asking", `{"toolPermission":7}`: "cannot read",
	} {
		writeFile(t, settings, body)
		o.Wake = ""
		c := wakeLine(t, "agy", o)
		if !strings.Contains(c.Info, says) || c.OK != (body == `{}`) || !c.OK && !strings.Contains(c.Fix, `"always"`) {
			t.Errorf("%s: %+v", body, c)
		}
		if o.Wake = daemon.WakeAlways; !wakeLine(t, "agy", o).OK {
			t.Errorf("%s: always does not wake", body)
		}
	}
	if note := SettingNote("agy", "", unknown); !strings.Contains(note, "cannot tell") {
		t.Error(note)
	}
	// The person changed agy's settings while the waiter waited.
	if ModeNow("agy", asks, o) == asks {
		t.Error("the settings are not read again at the wake")
	}
}
