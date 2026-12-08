package daemon

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/peer"
	"github.com/wallter/a2p2/internal/store"
)

// proxyCredsFile holds the credentials of the proxy a networking decision
// names, user:password as in a URL, mode 0600 (D80): never in the
// decision, status, an error or a log. Its first line is the id of the
// decision they belong to: they are written before that decision is
// recorded, so a decision that failed to record, or one recorded
// concurrently, never runs with another decision's credentials.
const proxyCredsFile = "proxy-credentials"

// writeProxyCredentials replaces the credentials file atomically with
// decision's creds, or removes it for "".
func writeProxyCredentials(home, decision, creds string) error {
	path := filepath.Join(home, proxyCredsFile)
	if creds == "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errors.New("proxy-credentials could not be removed")
		}
		return nil
	}
	f, err := os.CreateTemp(home, proxyCredsFile+".*")
	if err != nil {
		return errors.New("proxy-credentials could not be written")
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	err = f.Chmod(0o600)
	if err == nil {
		_, err = f.WriteString(decision + "\n" + creds + "\n")
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		return errors.New("proxy-credentials could not be written")
	}
	return nil
}

// readProxyCredentials reads the credentials of decision; "" when the
// file is absent or holds another decision's.
func readProxyCredentials(home, decision string) (string, error) {
	b, err := os.ReadFile(filepath.Join(home, proxyCredsFile))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", errors.New("proxy-credentials could not be read")
	}
	id, creds, _ := strings.Cut(string(b), "\n")
	if decision == "" || strings.TrimSpace(id) != decision {
		return "", nil
	}
	return strings.TrimSpace(creds), nil
}

// proxyDialer builds the proxy of n with creds (user:password, escaped
// as in a URL), or nil when n names none. Errors never hold the
// credentials.
func proxyDialer(n node.Network, creds string) (*peer.ProxyDialer, error) {
	if n.Proxy == "" || n.State != node.NetworkOutbound {
		return nil, nil
	}
	u, err := url.Parse(n.Proxy)
	if err != nil {
		return nil, errors.New("the proxy URL does not parse")
	}
	if creds != "" {
		info, err := url.Parse("http://" + creds + "@x")
		if err != nil || info.User == nil {
			return nil, errors.New("proxy-credentials is not user:password")
		}
		u.User = info.User
	}
	return peer.NewProxyDialer(u.String(), n.NoProxy)
}

// DecisionProxy is the proxy of decision n with the credentials kept in
// home, for checks a CLI makes beside the daemon; nil when n names none.
func DecisionProxy(home string, n node.Network) (*peer.ProxyDialer, error) {
	creds, err := readProxyCredentials(home, n.Request)
	if err != nil {
		return nil, err
	}
	return proxyDialer(n, creds)
}

// SavedNetwork is the latest networking decision in home's database, for
// a CLI that checks addresses while no daemon runs; off when the home has
// no database.
func SavedNetwork(ctx context.Context, home string) (node.Network, error) {
	path := filepath.Join(home, "a2p2.db")
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return node.Network{State: node.NetworkOff}, nil
	}
	st, err := store.Open(path)
	if err != nil {
		return node.Network{}, err
	}
	defer st.Close()
	return node.LoadNetwork(ctx, st)
}
