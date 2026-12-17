//go:build bench

package bench

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

var sizes = []int{200, 4096, 16300}

var benchKey = sync.OnceValue(func() *core.PrivateKey { return core.DeriveKey(make([]byte, 32)) })

func testKeys(node string) *core.PublicKey {
	if p := benchKey().Public(); p.NodeID() == node {
		return p
	}
	return nil
}

func newTestKey() *core.PrivateKey {
	k, err := core.GenerateKey()
	if err != nil {
		panic(err)
	}
	return k
}

func fields(size int) core.RecordFields {
	return core.RecordFields{Room: "r_" + fmt.Sprintf("%032x", 7), Epoch: "00000000000000a1", Seq: 1,
		Kind: core.KindMessage, Agent: "alice", Created: time.Now(), Text: text(size)}
}

func BenchmarkCompositeSign(b *testing.B) {
	k := benchKey()
	r, _ := core.NewRecord(k, fields(200))
	h := r.Header()
	b.SetBytes(int64(len(h)))
	b.ReportMetric(float64(len(h)), "header-bytes")
	for b.Loop() {
		if _, err := k.Sign("a2p2 record v3", h); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCompositeVerify(b *testing.B) {
	k := benchKey()
	r, _ := core.NewRecord(k, fields(200))
	h := r.Header()
	pub := k.Public()

	const batch = 64
	msgs, sigs := make([][]byte, batch), make([][]byte, batch)
	for i := range batch {
		msgs[i] = append(h[:len(h):len(h)], byte(i))
		var err error
		if sigs[i], err = k.Sign("a2p2 record v3", msgs[i]); err != nil {
			b.Fatal(err)
		}
	}
	i := 0
	for b.Loop() {
		if i%batch == 0 {
			b.StopTimer()
			core.ForgetVerified()
			b.StartTimer()
		}
		if !pub.Verify("a2p2 record v3", msgs[i%batch], sigs[i%batch]) {
			b.Fatal("bad")
		}
		i++
	}
}

func BenchmarkCompositeVerifyRemembered(b *testing.B) {
	k := benchKey()
	r, _ := core.NewRecord(k, fields(200))
	h, sig := r.Header(), r.Sig()
	pub := k.Public()
	pub.Verify("a2p2 record v3", h, sig)
	for b.Loop() {
		if !pub.Verify("a2p2 record v3", h, sig) {
			b.Fatal("bad")
		}
	}
}

func BenchmarkRecordNewAndVerified(b *testing.B) {
	for _, n := range sizes {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			k := benchKey()
			f := fields(n)
			for b.Loop() {
				r, err := core.NewRecord(k, f)
				if err != nil {
					b.Fatal(err)
				}
				if _, err := r.Verified(testKeys); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkRecordParse(b *testing.B) {
	for _, n := range sizes {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			r, _ := core.NewRecord(benchKey(), fields(n))
			w := r.Wire()
			b.SetBytes(int64(len(w)))
			for b.Loop() {
				if _, err := core.ParseRecord(w); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkRecordWire(b *testing.B) {
	r, _ := core.NewRecord(benchKey(), fields(200))
	for b.Loop() {
		_ = r.Wire()
	}
}

func BenchmarkSQLiteCommit(b *testing.B) {
	for _, sync := range []string{"FULL", "NORMAL", "OFF"} {
		b.Run(sync, func(b *testing.B) {
			dir := tmpHome(b)
			defer os.RemoveAll(dir)
			dsn := store.FileURI(filepath.Join(dir, "x.db")) + "?_txlock=immediate&_pragma=journal_mode(WAL)&_pragma=synchronous(" + sync + ")&_pragma=busy_timeout(5000)&_pragma=secure_delete(1)"
			db, err := sql.Open("sqlite", dsn)
			if err != nil {
				b.Fatal(err)
			}
			defer db.Close()
			db.SetMaxOpenConns(1)
			if _, err := db.Exec(`CREATE TABLE t (n INTEGER PRIMARY KEY, body BLOB)`); err != nil {
				b.Fatal(err)
			}
			row := make([]byte, 1024)
			for b.Loop() {
				tx, err := db.Begin()
				if err != nil {
					b.Fatal(err)
				}
				if _, err := tx.Exec(`INSERT INTO t (body) VALUES (?)`, row); err != nil {
					b.Fatal(err)
				}
				if err := tx.Commit(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkFsync(b *testing.B) {
	for _, how := range []string{"fsync", "File.Sync"} {
		b.Run(how, func(b *testing.B) {
			dir := tmpHome(b)
			defer os.RemoveAll(dir)
			f, err := os.Create(filepath.Join(dir, "f"))
			if err != nil {
				b.Fatal(err)
			}
			defer f.Close()
			buf := make([]byte, 4096)
			for b.Loop() {
				if _, err := f.Write(buf); err != nil {
					b.Fatal(err)
				}
				if how == "fsync" {
					err = syscall.Fsync(int(f.Fd()))
				} else {
					err = f.Sync()
				}
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

type inproc struct {
	dir   string
	st    *store.Store
	surf  *node.Surface
	agent string
	c     *localapi.Client
	srv   *http.Server
	sock  string
}

func newInproc(b testing.TB) *inproc {
	b.Helper()
	ctx := context.Background()
	x := &inproc{dir: tmpHome(b)}
	b.Cleanup(func() { os.RemoveAll(x.dir) })
	st, err := store.Open(filepath.Join(x.dir, "a2p2.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { st.Close() })
	x.st = st
	key := newTestKey()
	m := node.NewMachine(st, key, node.MachineOpts{})
	rooms, err := node.OpenRooms(ctx, m)
	if err != nil {
		b.Fatal(err)
	}
	if x.surf, err = node.OpenSurface(ctx, m, rooms, node.SurfaceOpts{Name: "bench"}); err != nil {
		b.Fatal(err)
	}
	a, err := x.surf.Register(ctx, "bench", "alice", "/w")
	if err != nil {
		b.Fatal(err)
	}
	x.agent = a.ID
	sock := filepath.Join(x.dir, "sock")
	x.sock = sock
	ln, err := net.Listen("unix", sock)
	if err != nil {
		b.Fatal(err)
	}
	x.srv = &http.Server{Handler: localapi.Handler(x.surf, localapi.Info{Version: "bench"}), ReadHeaderTimeout: 5 * time.Second}
	go x.srv.Serve(ln)
	b.Cleanup(func() { x.srv.Close() })
	x.c = localapi.NewClient(sock)
	return x
}

const fresh = 100

func (x *inproc) close() {
	x.srv.Close()
	x.st.Close()
	os.RemoveAll(x.dir)
}

func benchSend(b *testing.B, send func(x *inproc) error) {
	x := newInproc(b)
	for i := 0; i < b.N; i++ {
		if i > 0 && i%fresh == 0 {
			b.StopTimer()
			x.close()
			x = newInproc(b)
			b.StartTimer()
		}
		if err := send(x); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	x.close()
}

func BenchmarkSurfaceSend(b *testing.B) {
	for _, n := range sizes {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			ctx := context.Background()
			msg := text(n)
			benchSend(b, func(x *inproc) error {
				_, err := x.surf.Send(ctx, node.SendInput{Agent: x.agent, Text: msg})
				return err
			})
		})
	}
}

func BenchmarkSocketSend(b *testing.B) {
	for _, n := range sizes {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			ctx := context.Background()
			msg := text(n)
			benchSend(b, func(x *inproc) error {
				var m localapi.SendResp
				return x.c.Call(ctx, "send", localapi.SendReq{Agent: x.agent, Text: msg}, &m)
			})
		})
	}
}

func BenchmarkSurfaceSendAtHistory(b *testing.B) {
	for _, h := range []int{0, 1000, 5000} {
		b.Run(fmt.Sprint(h), func(b *testing.B) {
			x := newInproc(b)
			ctx := context.Background()
			in := node.SendInput{Agent: x.agent, Text: text(200)}
			for i := 0; i < h; i++ {
				if _, err := x.surf.Send(ctx, in); err != nil {
					b.Fatal(err)
				}
			}
			k := min(b.N, 100)
			b.ResetTimer()
			t0 := time.Now()
			for i := 0; i < k; i++ {
				if _, err := x.surf.Send(ctx, in); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(time.Since(t0).Nanoseconds())/float64(k), "ns/send")
		})
	}
}

func BenchmarkSocketFloor(b *testing.B) {
	x := newInproc(b)
	ctx := context.Background()
	for b.Loop() {
		_ = x.c.Call(ctx, "no-such-call", nil, nil)
	}
}

func BenchmarkSocketRequests(b *testing.B) {
	x := newInproc(b)
	ctx := context.Background()
	for b.Loop() {
		var r localapi.RequestsResp
		if err := x.c.Call(ctx, "requests", localapi.Empty{}, &r); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSocketInboxEmpty(b *testing.B) {
	x := newInproc(b)
	ctx := context.Background()
	for b.Loop() {
		var r localapi.InboxResp
		if err := x.c.Call(ctx, "inbox", localapi.InboxReq{Agent: x.agent}, &r); err != nil {
			b.Fatal(err)
		}
	}
}
