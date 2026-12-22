package localapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

const (
	Prefix = "/v2/"

	VersionPath = "/version"
)

const UnknownCall = "no such local API call"

var Program = "dev"

type VersionResp struct {
	Version   string   `json:"version"`
	APIPrefix string   `json:"api_prefix,omitempty"`
	Features  []string `json:"features,omitzero"`
}

func VersionText(daemon, program string) string {
	return fmt.Sprintf("the a2p2 daemon is version %s and this program is %s: run `a2p2 stop` and start your agent session again", daemon, program)
}

func serveVersions(mux *http.ServeMux, version string) {
	mux.HandleFunc("GET "+VersionPath, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, VersionResp{Version: version, APIPrefix: Prefix, Features: features()})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, Prefix) {

			writeJSON(w, http.StatusNotFound, refusal(UnknownCall, node.ErrorInvalid))
			return
		}
		writeJSON(w, http.StatusBadRequest, refusal(VersionText(version, "older or newer"), node.ErrorVersion))
	})
}

func IsVersion(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == node.ErrorVersion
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
	return &Error{Msg: VersionText(daemon.Version, Program), User: true, Code: node.ErrorVersion}
}

func RequireFeatures(have []string, need ...string) error {
	var missing []string
	for _, n := range need {
		if !slices.Contains(have, n) {
			missing = append(missing, n)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return restartError(strings.Join(missing, ", "))
}

// Short says whether the entry is in a form an older daemon refuses as not
// shown. A notice without a version has always had none.
func (e SeenEntry) Short() bool {
	short := func(id string) bool { return len(id) < core.IDHexLen && core.IsLowerHex(strings.ToLower(id)) }
	return e.Version == "" || short(e.Key) || short(e.Version)
}

// Needs names what a send asks of the daemon that an older one would misread:
// it would take All for an agent's label.
func (r SendReq) Needs() []string {
	if r.Thread && len(r.To) == 1 && r.To[0] == node.All {
		return []string{FeatureReplyAll}
	}
	return nil
}

func restartError(lacks string) error {
	return &Error{User: true, Code: node.ErrorVersion, Msg: "the daemon is older than this command and lacks " + lacks + ": restart it (run a2p2 stop, then the command again)"}
}

func (r InboxReq) Needs() []string {
	if !r.Filtered() {
		return nil
	}
	need := []string{FeatureInboxFilters}
	if len(r.Rooms) > 0 {
		need = append(need, FeatureInboxRooms)
	}
	if len(r.NotFirst) > 0 {
		need = append(need, FeatureInboxNotFirst)
	}
	if len(r.NotFrom) > 0 {
		need = append(need, FeatureInboxNotFrom)
	}
	if r.WaitMark {
		need = append(need, FeatureWaitMark)
	}
	if r.Snapshot {
		need = append(need, FeatureInboxSnapshot)
	}
	return need
}
