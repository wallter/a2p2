package daemon

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

type Config struct {
	Name      string   `json:"name,omitempty"`
	Advertise []string `json:"advertise,omitempty"`
	UI        string   `json:"ui,omitempty"`
	Secrets   any      `json:"secrets,omitempty"` // of a removed feature (D228): read, not used
	Wake      Wake     `json:"wake,omitempty"`
}

// Wake says whether mail wakes an idle session. Empty is "on": all but those
// that ask for no permission (harness.Wakes, D195).
type Wake string

const (
	WakeOff    Wake = "off"    // never
	WakeAlways Wake = "always" // also in sessions that ask for no permission
)

func (w *Wake) UnmarshalJSON(b []byte) error {
	var s string
	_ = json.Unmarshal(b, &s)
	if s == "on" {
		return nil
	}
	if *w = Wake(s); *w != WakeOff && *w != WakeAlways {
		return fmt.Errorf(`"wake" must be "on" (as when left out: every session that asks for permission), "off" or "always" (found %s)`, b)
	}
	return nil
}

const (
	DefaultUI     = "127.0.0.1:7422"
	DefaultListen = "0.0.0.0:7423"
)

func Home() string {
	if h := os.Getenv("A2P2_HOME"); h != "" {
		return h
	}
	d, err := os.UserHomeDir()
	if err != nil {
		return ".a2p2"
	}
	return filepath.Join(d, ".a2p2")
}

func PrepareHome(home string) error {
	if err := makeHome(home); err != nil {
		return err
	}
	return CheckHome(home)
}

func CheckHome(home string) error {
	fi, err := os.Lstat(home)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a directory (symlinks are not followed)", home)
	}
	if err := checkPrivate(fi, home); err != nil {
		return err
	}
	_, err = checkAncestors(home)
	return err
}

func HomeWarnings(home string) []string {
	if CheckHome(home) != nil {
		return nil
	}
	w, _ := checkAncestors(home)
	return w
}

func LoadConfig(home string) (Config, error) {
	var c Config
	b, err := os.ReadFile(filepath.Join(home, "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return Config{}, configError(err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Config{}, errors.New("config.json: more than one JSON value")
	}
	return c, nil
}

var retiredConfigKeys = []string{"listen", "status_stale"}

func configError(err error) error {
	if quoted, ok := strings.CutPrefix(err.Error(), `json: unknown field `); ok {
		key, uerr := strconv.Unquote(quoted)
		if uerr != nil {
			key = quoted
		}
		if slices.Contains(retiredConfigKeys, key) {
			return fmt.Errorf("config.json: %q is no longer used; remove it", key)
		}
		return fmt.Errorf("config.json: %q is not a config key; remove it", key)
	}
	return fmt.Errorf("config.json: %w", err)
}
