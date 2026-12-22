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

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestAConfigErrorSaysWhatToChange(t *testing.T) {
	t.Parallel()
	for body, want := range map[string]string{
		`{"secrets":"on"}`:  `config.json: "secrets" must be true or false (found "on"; change it to true)`,
		`{"secrets":"off"}`: `config.json: "secrets" must be true or false (found "off"; change it to true or false)`,
		`{"listen":"x"}`:    `config.json: "listen" is no longer used; remove it`,
		`{"colour":"red"}`:  `config.json: "colour" is not a config key; remove it`,
	} {
		if _, err := LoadConfig(writeConfig(t, body)); err == nil || err.Error() != want {
			t.Errorf("%s: %v", body, err)
		}
	}
}

func TestConnectAndStartRefuseABadConfigWithItsMessage(t *testing.T) {
	t.Parallel()
	home := writeConfig(t, `{"secrets":"on"}`)
	if err := os.Chmod(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Connect(t.Context(), home); err == nil || !strings.Contains(err.Error(), `change it to true`) {
		t.Fatalf("connect: %v", err)
	}
	if err := RunWith(t.Context(), home, "test", RunOpts{}); err == nil || !strings.Contains(err.Error(), `change it to true`) {
		t.Fatalf("run: %v", err)
	}
}

func TestAnUnknownConfigKeyIsRefusedNamingIt(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"listen", "colour", "status_stale"} {
		_, err := LoadConfig(writeConfig(t, `{"name":"a","`+key+`":"x"}`))
		if err == nil || !strings.Contains(err.Error(), key) {
			t.Fatalf("%s: %v", key, err)
		}
	}
	if _, err := LoadConfig(writeConfig(t, `{"name":"a"}{"listen":"x"}`)); err == nil {
		t.Fatal("a second value after the config was accepted")
	}
	if _, err := LoadConfig(writeConfig(t, `{"name":"a"}]`)); err == nil {
		t.Fatal("a stray bracket after the config was accepted")
	}
	if _, err := LoadConfig(writeConfig(t, `{"a\"b":1}`)); err == nil || !strings.Contains(err.Error(), `"a\"b" is not a config key`) {
		t.Fatalf("a key with a quote: %v", err)
	}
	body := `{"name":"a","UI":"127.0.0.1:0","advertise":["192.0.2.1:7423"]}`
	c, err := LoadConfig(writeConfig(t, body))
	if err != nil || c.Name != "a" || c.UI != "127.0.0.1:0" || !slices.Equal(c.Advertise, []string{"192.0.2.1:7423"}) {
		t.Fatalf("config %+v %v", c, err)
	}
}

func TestTheWakeKeyTakesOffOrAlwaysAndNamesThemOtherwise(t *testing.T) {
	t.Parallel()
	for body, want := range map[string]Wake{`{}`: "", `{"wake":"off"}`: WakeOff, `{"wake":"\u006fff"}`: WakeOff, `{"wake":"always"}`: WakeAlways} {
		if c, err := LoadConfig(writeConfig(t, body)); err != nil || c.Wake != want {
			t.Errorf("%s: %q %v", body, c.Wake, err)
		}
	}
	for _, v := range []string{`"on"`, `"Off"`, `""`, `false`, `true`, `null`, `1`, `["off"]`} {
		c, err := LoadConfig(writeConfig(t, `{"wake":`+v+`}`))
		if err == nil || !strings.Contains(err.Error(), `"wake" must be "off" or "always", or left out`) || c.Wake != "" {
			t.Errorf("%s: %q %v", v, c.Wake, err)
		}
	}
}

func TestTheSecretsKeyIsABoolAndAnythingElseIsRefused(t *testing.T) {
	t.Parallel()
	for body, want := range map[string]bool{`{}`: false, `{"secrets":false}`: false, `{"secrets":true}`: true, `{"secrets":null}`: false} {
		c, err := LoadConfig(writeConfig(t, body))
		if err != nil || c.SecretsEnabled() != want {
			t.Fatalf("%s: %+v %v", body, c, err)
		}
	}
	for _, v := range []string{`"on"`, `"off"`, `"yes"`, `1`} {
		if _, err := LoadConfig(writeConfig(t, `{"secrets":`+v+`}`)); err == nil || !strings.Contains(err.Error(), "secrets") {
			t.Fatalf("%s: %v", v, err)
		}
	}
}
