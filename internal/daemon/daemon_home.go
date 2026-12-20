package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

type Config struct {
	Name      string   `json:"name,omitempty"`
	Advertise []string `json:"advertise,omitempty"`
	UI        string   `json:"ui,omitempty"`
	Secrets   string   `json:"secrets,omitempty"`
}

const (
	SecretsOff = "off"
	SecretsOn  = "on"
)

func (c Config) SecretsEnabled() bool { return c.Secrets == SecretsOn }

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
	c, _, err := loadConfig(home)
	return c, err
}

func loadConfig(home string) (Config, []string, error) {
	var c Config
	b, err := os.ReadFile(filepath.Join(home, "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return c, nil, nil
	}
	if err != nil {
		return c, nil, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, nil, fmt.Errorf("config.json: %w", err)
	}
	var keys map[string]json.RawMessage
	_ = json.Unmarshal(b, &keys)
	if string(keys["secrets"]) == "null" {
		return c, nil, fmt.Errorf("config.json: secrets is null; use %q or %q", SecretsOff, SecretsOn)
	}
	switch c.Secrets {
	case "", SecretsOff, SecretsOn:
	default:
		return c, nil, fmt.Errorf("config.json: secrets is %s; use %q or %q", strconv.Quote(c.Secrets), SecretsOff, SecretsOn)
	}

	known := map[string]bool{}
	for _, f := range reflect.VisibleFields(reflect.TypeFor[Config]()) {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		known[strings.ToLower(name)] = true
	}
	var warn []string
	for k := range keys {
		if !known[strings.ToLower(k)] {
			warn = append(warn, "config.json holds "+strconv.Quote(k)+", which a2p2 does not read; it is ignored")
		}
	}
	slices.Sort(warn)
	return c, warn, nil
}
