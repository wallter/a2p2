package localapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/wallter/a2p2/internal/node"
)

// API numbers the local API, and every call has it in its path. Raise it, and
// Prefix with it, when a program of the old number would misread an answer or
// have a request misread; a new call or an optional field needs no new number.
// A program and a daemon of different numbers refuse each other in one place:
// Client.versionError, and serveVersions for the daemon.
const (
	API    = 3
	Prefix = "/v3/"

	// The paths below stay the same for ever: any a2p2 can ask any daemon for
	// its version and stop it.
	VersionPath = "/version"
	StopPath    = "/v2/stop"
)

func callPath(name string) string {
	if name == "stop" {
		return StopPath
	}
	return Prefix + name
}

const UnknownCall = "no such local API call"

var Program = "dev"

type VersionResp struct {
	Version string `json:"version"`
	API     int    `json:"api"` // 0 for a daemon before number 3
}

// VersionText is the refusal of a program and a daemon that do not understand
// each other, for the one who reads it at the program.
func VersionText(daemon VersionResp, program string) string {
	if daemon.API > API {
		return fmt.Sprintf("this a2p2 (%s) is older than the running a2p2 daemon (%s): start it again, or the agent session it belongs to", program, daemon.Version)
	}
	return fmt.Sprintf("the running a2p2 daemon (%s) is older than this a2p2 (%s): run a2p2 stop, then the command again", daemon.Version, program)
}

func serveVersions(mux *http.ServeMux, version string) {
	mux.HandleFunc("GET "+VersionPath, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, VersionResp{Version: version, API: API})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, Prefix) {
			writeJSON(w, http.StatusNotFound, refusal(UnknownCall, node.ErrorInvalid))
			return
		}
		writeJSON(w, http.StatusBadRequest, refusal("the a2p2 daemon ("+version+") serves another version of the local API: start your agent session again, or run a2p2 stop if this program is the newer one", node.ErrorVersion))
	})
}

func IsVersion(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == node.ErrorVersion
}

// IsUnavailable reports whether no daemon answered, or one that is starting or
// stopping.
func IsUnavailable(err error) bool {
	return err != nil && RefusalOf(err).Code == node.ErrorUnavailable
}

func (c *Client) DaemonVersion(ctx context.Context) (VersionResp, error) {
	hr, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://a2p2"+VersionPath, nil)
	if err != nil {
		return VersionResp{}, err
	}
	c.withKey(hr)
	res, err := c.hc.Do(hr)
	if err != nil {
		return VersionResp{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return VersionResp{}, errors.New(res.Status)
	}
	const maxReply = 1 << 20
	body, err := readReply(res.Body, res.ContentLength, maxReply)
	if err != nil {
		return VersionResp{}, err
	}
	var v VersionResp
	if err := json.Unmarshal(body, &v); err != nil {
		return VersionResp{}, err
	}
	if strings.TrimSpace(v.Version) == "" {
		return VersionResp{}, errors.New("daemon did not report a version")
	}
	return v, nil
}

func (c *Client) versionError(ctx context.Context) error {
	daemon, err := c.DaemonVersion(ctx)
	if err != nil {
		daemon.Version = "of another version"
	}
	return &Error{Msg: VersionText(daemon, Program), User: true, Code: node.ErrorVersion}
}

// unknownCall explains a call that the daemon does not have. Builds with the
// same number can differ by a call: that is a version matter too, but nothing
// says which is older. In one build it is a mistake.
func (c *Client) unknownCall(ctx context.Context, name string) error {
	daemon, err := c.DaemonVersion(ctx)
	if err != nil || daemon.API != API {
		return c.versionError(ctx)
	}
	msg := fmt.Sprintf("the running a2p2 daemon (%s) has no call %s", daemon.Version, name)
	if daemon.Version == Program {
		return &Error{Msg: msg, User: true, Code: node.ErrorInvalid}
	}
	msg += fmt.Sprintf(": if it is older than this a2p2 (%s), run a2p2 stop, then the command again", Program)
	return &Error{Msg: msg, User: true, Code: node.ErrorVersion}
}

// CompareVersions is -1 if a is the older release, 1 if it is the newer one,
// and 0 if they are of the same release or one of them names none.
func CompareVersions(a, b string) int {
	x, xok := versionCore(a)
	y, yok := versionCore(b)
	if !xok || !yok {
		return 0
	}
	return slices.Compare(x[:], y[:])
}

func versionCore(v string) (n [3]int, ok bool) {
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return n, false
	}
	for i, p := range parts {
		x, err := strconv.Atoi(p)
		if err != nil || x < 0 {
			return n, false
		}
		n[i] = x
	}
	return n, true
}
