package localapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/wallter/a2p2/internal/node"
)

// The local API's version (D91). Every call is POST Prefix<name>. A change
// that breaks a route or a field raises API and the prefix with it, and the
// daemon then serves only the new one; a field added within a version is
// announced in Status.Features. A daemon and a program of different API
// versions refuse each other with VersionText.
const (
	API    = 2
	Prefix = "/v2/"
	// VersionPath answers GET with VersionResp in every version from 2 on,
	// so a program learns which API a daemon speaks.
	VersionPath = "/version"
	// StopPath is the stop of every a2p2 daemon, older ones included, so
	// that any a2p2 binary can stop any daemon, whatever its version, as
	// VersionText asks the person to do.
	StopPath = "/v1/stop"
)

// Program is the version of the binary using this package, set by main;
// the refusal of a daemon of another API version names it.
var Program = "dev"

// VersionResp is the answer at VersionPath: the daemon's build and the API
// it speaks.
type VersionResp struct {
	Version string `json:"version"`
	API     int    `json:"api"`
}

// VersionText is the refusal when the daemon (version daemon) and the
// program (version program) speak different local APIs.
func VersionText(daemon, program string) string {
	return fmt.Sprintf("the a2p2 daemon is version %s and this program is %s: run `a2p2 stop` and start your agent session again", daemon, program)
}

// serveVersions adds to mux what every API version needs besides its
// calls: the version, the stop every daemon serves, and for any other path
// outside Prefix (a program of another API version) the refusal that says
// so, as a 400 JSON refusal that a2p2 clients of every version print.
func serveVersions(mux *http.ServeMux, version string, stop func(context.Context, Empty) (Empty, error)) {
	mux.HandleFunc("GET "+VersionPath, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, VersionResp{Version: version, API: API})
	})
	mux.HandleFunc("POST "+StopPath, func(w http.ResponseWriter, r *http.Request) {
		resp, _ := stop(r.Context(), Empty{})
		writeJSON(w, http.StatusOK, resp)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, Prefix) {
			// The path is not echoed: it may be any length.
			writeJSON(w, http.StatusNotFound, refusal("no such local API call", node.ErrorInvalid))
			return
		}
		writeJSON(w, http.StatusBadRequest, refusal(VersionText(version, "older or newer"), node.ErrorVersion))
	})
}

// IsVersion reports whether err is the refusal of a daemon of another API
// version.
func IsVersion(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == node.ErrorVersion
}

// versionError is the refusal for a daemon that answered a call of this
// API as one of another: its build is asked at VersionPath, or, for a
// daemon of API 1, in its status.
func (c *Client) versionError(ctx context.Context) error {
	daemon := "of another version"
	var v VersionResp
	if c.get(ctx, http.MethodGet, VersionPath, &v) == nil && v.Version != "" {
		daemon = v.Version
	} else if c.get(ctx, http.MethodPost, "/v1/status", &v) == nil && v.Version != "" {
		daemon = v.Version
	}
	return &Error{Msg: VersionText(daemon, Program), User: true, Code: node.ErrorVersion}
}

// get calls path with no body and decodes a 200 answer into resp.
func (c *Client) get(ctx context.Context, method, path string, resp any) error {
	hr, err := http.NewRequestWithContext(ctx, method, "http://a2p2"+path, nil)
	if err != nil {
		return err
	}
	c.withKey(hr)
	res, err := c.hc.Do(hr)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errors.New(res.Status)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(resp)
}
