package daemon

// The state directory and its config: $A2P2_HOME, what prepares and
// checks it, and config.json with its warnings.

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
	"time"

	"github.com/wallter/a2p2/internal/node"
)

// Config is home/config.json. Everything is optional.
type Config struct {
	Name      string   `json:"name,omitempty"`      // machine name shown to peers; default: hostname
	Advertise []string `json:"advertise,omitempty"` // addresses to give peers instead of detected ones
	UI        string   `json:"ui,omitempty"`        // web UI address; default 127.0.0.1:7422
	// StatusStale is how long a working agent may go without a state report
	// before the page shows it as unknown, as a duration such as "10m"
	// (D116); default node.DefaultStatusStale.
	StatusStale string `json:"status_stale,omitempty"`
}

// StatusStaleAfter is the configured status_stale, or the default when it
// is not set.
func (c Config) StatusStaleAfter() (time.Duration, error) {
	if c.StatusStale == "" {
		return node.DefaultStatusStale, nil
	}
	d, err := time.ParseDuration(c.StatusStale)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("config.json: status_stale %q is not a positive duration such as \"10m\"", c.StatusStale)
	}
	return d, nil
}

const (
	DefaultUI     = "127.0.0.1:7422"
	DefaultListen = "0.0.0.0:7423"
)

// Home returns the state directory: $A2P2_HOME or ~/.a2p2.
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

// PrepareHome creates the state directory if needed and refuses to use one
// that other users could read or that belongs to someone else: the socket in
// it grants full control of the node.
func PrepareHome(home string) error {
	if err := makeHome(home); err != nil {
		return err
	}
	return CheckHome(home)
}

// CheckHome verifies an existing state directory without creating anything.
// Clients call it before dialing the socket inside: a socket in a directory
// someone else controls could be an impostor that reads what we send it.
// The directories above it are checked too, since a user who can change one
// could put another directory at the home's path later, while a client
// that checked once keeps dialing the path.
func CheckHome(home string) error {
	fi, err := os.Lstat(home)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a directory (symlinks are not followed)", home)
	}
	if err := checkPrivate(fi, home); err != nil { // sys_unix.go, sys_windows.go
		return err
	}
	_, err = checkAncestors(home)
	return err
}

// HomeWarnings are what CheckHome accepts but a person should know: a
// directory above the home that a group this user is in can change, so
// that anyone else in the group could replace the home. Status and doctor
// print them and the daemon logs them at start. None when CheckHome fails.
func HomeWarnings(home string) []string {
	if CheckHome(home) != nil {
		return nil
	}
	w, _ := checkAncestors(home)
	return w
}

// LoadConfig reads home/config.json; a missing file is the empty Config.
func LoadConfig(home string) (Config, error) {
	c, _, err := loadConfig(home)
	return c, err
}

// loadConfig is LoadConfig with a warning for each key it does not read:
// every unknown one, naming the key, says it is ignored.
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
	_ = json.Unmarshal(b, &keys) // it parsed as an object above
	for k := range keys {
		// An omitted key is the default; one that is there, empty or null, is a mistake.
		if strings.EqualFold(k, "status_stale") && c.StatusStale == "" {
			return c, nil, fmt.Errorf("config.json: status_stale is empty or null; give a duration such as \"10m\" or leave the key out")
		}
	}
	if _, err := c.StatusStaleAfter(); err != nil {
		return c, nil, err
	}
	// Keys compare as encoding/json matches them: without case.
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
