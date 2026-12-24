package peer

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/wire"
)

type notHeld struct{}

func (notHeld) ServeGet(context.Context, string, wire.FileGet) (*wire.FileServe, error) {
	return nil, wire.ErrNotHeldFile
}

func (notHeld) ServePut(context.Context, string, wire.FilePut, io.Reader) (int64, error) {
	return 0, wire.ErrNotHeldFile
}

func TestFileRequestsDoNotSpendThePullExchangesAdmission(t *testing.T) {
	t.Parallel()
	lim := newLimiter()
	at := time.Now()
	lim.now = func() time.Time { return at }
	mux := http.NewServeMux()
	mux.Handle(pathFileV3, fileRoute(notHeld{}))
	mux.HandleFunc("POST "+pathPullV3, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	h := guard(limiters{member: lim, stranger: newLimiter()}, mux, nil)
	lc := testConn(t, poolMember, func(string) bool { return true })
	do := func(method, path string) int {
		r := httptest.NewRequest(method, path, nil)
		r = r.WithContext(context.WithValue(r.Context(), connKey{}, lc))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	p := filePathOf("r_"+strings.Repeat("0", 32), strings.Repeat("1", 64), strings.Repeat("e", 96))
	limited := 0
	for i := 0; i < int(rateBurst)+20; i++ {
		if do(http.MethodGet, p) == http.StatusTooManyRequests {
			limited++
		}
	}
	if limited == 0 {
		t.Error("the file route admitted a burst past its bucket")
	}
	if code := do(http.MethodPost, pathPullV3); code != http.StatusOK {
		t.Fatalf("file requests spent the pull exchange's admission: %d", code)
	}
}
