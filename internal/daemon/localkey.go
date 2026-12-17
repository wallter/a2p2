package daemon

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

const localKeyFile = "local.key"

func localKeyPath(home string) string { return filepath.Join(home, localKeyFile) }

func writeLocalKey(home string) (string, error) {
	key, err := newToken()
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(localKeyPath(home), []byte(key+"\n"), 0o600); err != nil {
		return "", err
	}
	return key, nil
}

func readLocalKey(home string) string {
	b, err := os.ReadFile(localKeyPath(home))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

var errNoKey = errors.New("this a2p2 daemon needs the local key from its home directory")

func requireKey(key string, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get(localapi.KeyHeader)
		if subtle.ConstantTimeCompare([]byte(got), []byte(key)) != 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(localapi.Refusal{Error: errNoKey.Error(), Code: node.ErrorNotAllowed})
			return
		}
		h.ServeHTTP(w, r)
	})
}

func Client(home string) *localapi.Client {
	return localapi.NewClient(sockPath(home)).WithKey(func() string { return readLocalKey(home) })
}
