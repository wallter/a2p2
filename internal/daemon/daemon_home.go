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
)

// Config is home/config.json. Everything is optional.
type Config struct {
	Name      string   `json:"name,omitempty"`      // machine name shown to peers; default: hostname
	Advertise []string `json:"advertise,omitempty"` // addresses to give peers instead of detected ones
	UI        string   `json:"ui,omitempty"`        // web UI address; default 127.0.0.1:7422
	// LinkAdvertise is this machine's own link URL (https://host[:port][/prefix],
	// PROTOCOL 5.1), given to peers in the addrs of its pulls and in its
	// invites while networking is on. Nothing here serves it yet: the link
	// listener is separate (link_listen).
	LinkAdvertise string `json:"link_advertise,omitempty"`
	// LinkPeers are link URLs a person gives for peers, node id to URL:
	// the only link URLs this machine may dial besides those of invites it
	// accepted. A URL another member lists is held, never dialled.
	LinkPeers map[string]string `json:"link_peers,omitempty"`
	// LinkListen is the inspectable link's listener (PROTOCOL 11), plain
	// HTTP/1.1, e.g. "127.0.0.1:8080" behind an ingress or a local TLS
	// proxy; absent: none. It runs only while networking is on.
	LinkListen string `json:"link_listen,omitempty"`
	// LinkListenPublic allows a link_listen address that is not loopback:
	// room text then crosses that network in plain HTTP, and status warns.
	LinkListenPublic bool `json:"link_listen_public,omitempty"`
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
