// Package config is the bridge home (design section 7): config.json and,
// with no keychain support yet, secrets/slack.json, every file mode 0600 in
// a directory mode 0700. The home is $A2P2_BRIDGE_HOME, or ~/.a2p2-bridge;
// it is separate from the a2p2 home, so a2p2 never holds a platform token.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Home returns $A2P2_BRIDGE_HOME or ~/.a2p2-bridge.
func Home() string {
	if h := os.Getenv("A2P2_BRIDGE_HOME"); h != "" {
		return h
	}
	d, err := os.UserHomeDir()
	if err != nil {
		return ".a2p2-bridge"
	}
	return filepath.Join(d, ".a2p2-bridge")
}

// A2P2Home returns $A2P2_HOME or ~/.a2p2, as a2p2 itself does.
func A2P2Home() string {
	if h := os.Getenv("A2P2_HOME"); h != "" {
		return h
	}
	d, err := os.UserHomeDir()
	if err != nil {
		return ".a2p2"
	}
	return filepath.Join(d, ".a2p2")
}

// Config is config.json: one personal Slack binding.
type Config struct {
	// A2P2Home is the daemon's home; empty means $A2P2_HOME or ~/.a2p2.
	A2P2Home string `json:"a2p2_home,omitempty"`
	// Label is the relay label the bridge registers (C3); default slack.
	Label string `json:"label,omitempty"`
	Slack Slack  `json:"slack"`
	// EnabledAt is when a person enabled the binding at a terminal; only
	// questions created after it go out (B8). Zero: not enabled.
	EnabledAt time.Time `json:"enabled_at,omitempty"`
	// PollSeconds is how often alerts are read (section 3.4); default 5.
	PollSeconds int `json:"poll_seconds,omitempty"`
}

// Slack names the installation and the one person whose answers count
// (B12). The bridge checks every event against these ids, never a name.
type Slack struct {
	AppID  string `json:"app_id"`  // api_app_id, A...
	TeamID string `json:"team_id"` // the workspace, T...
	Owner  string `json:"owner"`   // the person's user id, U... or W...
}

// Secrets are the two Slack tokens (B25, B26).
type Secrets struct {
	BotToken string `json:"bot_token"` // xoxb-
	AppToken string `json:"app_token"` // xapp-, connections:write
}

func (c Config) LabelOrDefault() string {
	if c.Label == "" {
		return "slack"
	}
	return c.Label
}

func (c Config) A2P2HomeOrDefault() string {
	if c.A2P2Home == "" {
		return A2P2Home()
	}
	return c.A2P2Home
}

func (c Config) Poll() time.Duration {
	if c.PollSeconds <= 0 {
		return 5 * time.Second
	}
	return time.Duration(c.PollSeconds) * time.Second
}

// Check reports what is missing before the bridge may run.
func (c Config) Check() error {
	var miss []string
	if !strings.HasPrefix(c.Slack.AppID, "A") {
		miss = append(miss, "slack.app_id (A...)")
	}
	if !strings.HasPrefix(c.Slack.TeamID, "T") && !strings.HasPrefix(c.Slack.TeamID, "E") {
		miss = append(miss, "slack.team_id (T...)")
	}
	if !strings.HasPrefix(c.Slack.Owner, "U") && !strings.HasPrefix(c.Slack.Owner, "W") {
		miss = append(miss, "slack.owner (U... or W..., the person's member id)")
	}
	if len(miss) > 0 {
		return fmt.Errorf("config.json needs %s", strings.Join(miss, ", "))
	}
	if c.EnabledAt.IsZero() {
		return errors.New("the binding is not enabled: the person runs a2p2-bridge enable at a terminal")
	}
	return nil
}

// BindingKey names the installation and person the state belongs to.
func (c Config) BindingKey() string {
	return c.Slack.AppID + "/" + c.Slack.TeamID + "/" + c.Slack.Owner
}

// CheckHome refuses a bridge home, or its secrets folder, that is a link,
// another user's, or open to other users, before a token is written.
func CheckHome(home string) error {
	for _, d := range []string{home, filepath.Join(home, "secrets")} {
		fi, err := os.Lstat(d)
		if err != nil {
			return err
		}
		if !fi.IsDir() {
			return fmt.Errorf("%s is not a directory (links are not followed)", d)
		}
		if fi.Mode().Perm()&0o077 != 0 {
			return fmt.Errorf("%s is open to other users; run: chmod 700 %s", d, d)
		}
		if err := ownedByMe(fi, d); err != nil {
			return err
		}
	}
	return nil
}

// Prepare creates home (mode 0700) and its secrets folder if needed.
func Prepare(home string) error {
	for _, d := range []string{home, filepath.Join(home, "secrets")} {
		if fi, err := os.Lstat(d); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s is a link; the bridge home and its secrets folder must be real directories", d)
		}
	}
	if err := os.MkdirAll(filepath.Join(home, "secrets"), 0o700); err != nil {
		return err
	}
	for _, d := range []string{home, filepath.Join(home, "secrets")} {
		if err := os.Chmod(d, 0o700); err != nil {
			return err
		}
	}
	return nil
}

func Load(home string) (Config, error) {
	var c Config
	b, err := os.ReadFile(filepath.Join(home, "config.json"))
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("config.json: %w", err)
	}
	return c, nil
}

func Save(home string, c Config) error {
	b, _ := json.MarshalIndent(c, "", "  ")
	return writePrivate(filepath.Join(home, "config.json"), append(b, '\n'))
}

// LoadSecrets reads the tokens. An error never contains a token.
func LoadSecrets(home string) (Secrets, error) {
	var s Secrets
	p := filepath.Join(home, "secrets", "slack.json")
	fi, err := os.Stat(p)
	if err != nil {
		return s, errors.New("no Slack tokens: run a2p2-bridge token set at a terminal")
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return s, fmt.Errorf("%s is readable by other users; run: chmod 600 %s", p, p)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return s, err
	}
	if json.Unmarshal(b, &s) != nil {
		return s, errors.New("secrets/slack.json is not valid JSON")
	}
	if !strings.HasPrefix(s.BotToken, "xoxb-") || !strings.HasPrefix(s.AppToken, "xapp-") {
		return s, errors.New("secrets/slack.json needs a bot token (xoxb-) and an app-level token (xapp-)")
	}
	return s, nil
}

func SaveSecrets(home string, s Secrets) error {
	b, _ := json.Marshal(s)
	return writePrivate(filepath.Join(home, "secrets", "slack.json"), append(b, '\n'))
}

// writePrivate writes b to p, mode 0600, through a temporary file.
func writePrivate(p string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(p), ".tmp-*") // new, exclusive, mode 0600
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(b); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	f.Close()
	return os.Rename(tmp, p)
}
