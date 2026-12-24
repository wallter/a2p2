// The page's address. The port it last had is tried again, so that an open tab
// and what it keeps survive a restart, also when the usual port was taken.
package daemon

import (
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const pagePortFile = "page.port"

// listenPage listens at configured (config.json "ui"), at the port the home
// remembers, at DefaultUI if nothing is configured, or at any free port. It
// returns no listener and why, if none of them works.
func listenPage(home, configured string, listen func(string) (net.Listener, error)) (net.Listener, string) {
	wanted := configured
	if wanted == "" {
		wanted = DefaultUI
	}
	host, _, _ := net.SplitHostPort(wanted)
	addrs := []string{wanted, net.JoinHostPort(host, "0")}
	path := filepath.Join(home, pagePortFile)
	b, _ := os.ReadFile(path)
	if port, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 16); err == nil && port != 0 {
		last := net.JoinHostPort(host, strconv.FormatUint(port, 10))
		at := 0 // before the default
		if configured != "" {
			at = 1
		}
		addrs = append(addrs[:at], append([]string{last}, addrs[at:]...)...)
	}
	var err error
	for _, addr := range addrs {
		var ln net.Listener
		if ln, err = listen(addr); err != nil {
			continue
		}
		_, port, _ := net.SplitHostPort(ln.Addr().String())
		if addr != wanted {
			slog.Warn("the page's address is taken, or an open tab is elsewhere; a2p2 ui opens the right one", "wanted", wanted, "ui", ln.Addr().String())
		}
		if err := os.WriteFile(path, []byte(port+"\n"), 0o600); err != nil {
			slog.Warn("the page's port is not remembered", "err", err)
		}
		return ln, ""
	}
	slog.Warn("the page is off: it could not listen on its address or on any free port; "+
		"the daemon runs without it", "wanted", wanted, "err", err)
	return nil, err.Error()
}
