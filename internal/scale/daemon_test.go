//go:build scale

package scale

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/pprof"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/surfacetest"
)

// TestMain runs a daemon instead of the tests in the processes that process starts.
func TestMain(m *testing.M) {
	home := os.Getenv("SCALE_DAEMON")
	if home == "" {
		os.Exit(surfacetest.InOwnHome(m.Run))
	}
	ctx, stop := context.WithCancel(context.Background())
	o := daemon.RunOpts{Listen: func(addr string) (net.Listener, error) {
		ln, err := net.Listen("tcp", addr)
		return countedListener{ln}, err
	}}
	go func() { answer(os.Stdin, os.Stdout); stop() }()
	if err := daemon.RunWith(ctx, home, "scale", o); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

var wire atomic.Int64 // bytes both ways over the connections that this daemon accepted

type countedListener struct{ net.Listener }

func (l countedListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	if d := delay(); d > 0 {
		c = delayed(c, d)
	}
	return countedConn{c}, nil
}

type countedConn struct{ net.Conn }

func (c countedConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	wire.Add(int64(n))
	return n, err
}

func (c countedConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	wire.Add(int64(n))
	return n, err
}

// answer serves the lines "usage" and "profile PATH" (a second one ends it).
func answer(in io.Reader, out io.Writer) {
	var f *os.File
	for sc := bufio.NewScanner(in); sc.Scan(); {
		cmd, path, _ := strings.Cut(sc.Text(), " ")
		switch {
		case cmd == "usage":
			var ru syscall.Rusage
			check(syscall.Getrusage(syscall.RUSAGE_SELF, &ru))
			cpu := time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
			fmt.Fprintln(out, cpu.Microseconds(), wire.Load())
		case f == nil:
			f = must(os.Create(path))
			check(pprof.StartCPUProfile(f))
			fmt.Fprintln(out, "started")
		default:
			pprof.StopCPUProfile()
			check(f.Close())
			f = nil
			fmt.Fprintln(out, "written")
		}
	}
}

type process struct {
	cmd     *exec.Cmd
	home    string
	c       *localapi.Client
	in      io.WriteCloser
	out     *bufio.Reader
	started time.Duration // until it answered
}

func (w *world) start(t *testing.T, i int) *process {
	home := w.homes[i]
	p := &process{home: home, cmd: exec.Command(os.Args[0]), c: localapi.NewClient(filepath.Join(home, "sock"))}
	p.cmd.Env = append(os.Environ(), "SCALE_DAEMON="+home, "A2P2_HOME="+home)
	log := must(os.Create(filepath.Join(home, "stderr")))
	defer log.Close()
	p.cmd.Stderr = log
	p.in = must(p.cmd.StdinPipe())
	p.out = bufio.NewReader(must(p.cmd.StdoutPipe()))
	if _, err := os.Stat(filepath.Join(home, "config.json")); err != nil {
		ui := must(net.Listen("tcp", "127.0.0.1:0"))
		cfg := fmt.Sprintf(`{"name":%q,"ui":%q}`, filepath.Base(home), ui.Addr())
		ui.Close()
		check(os.WriteFile(filepath.Join(home, "config.json"), []byte(cfg), 0o600))
	}
	at := time.Now()
	check(p.cmd.Start())
	t.Cleanup(p.stop)
	for {
		if _, err := p.c.BriefStatus(context.Background()); err == nil {
			p.started = time.Since(at)
			return p
		}
		if time.Since(at) > time.Minute {
			t.Fatalf("%s did not start: %s", home, must(os.ReadFile(log.Name())))
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (p *process) stop() {
	if p.cmd != nil {
		p.in.Close()
		_ = p.cmd.Wait()
		p.cmd = nil
	}
}

func (p *process) ask(line string) string {
	must(fmt.Fprintln(p.in, line))
	return strings.TrimSpace(must(p.out.ReadString('\n')))
}

func (p *process) usage() (cpu time.Duration, bytes int64) {
	var us int64
	must(fmt.Sscan(p.ask("usage"), &us, &bytes))
	return time.Duration(us) * time.Microsecond, bytes
}

// memory is the resident and the peak memory, in MiB.
func (p *process) memory() (now, peak float64) {
	for _, l := range strings.Split(string(must(os.ReadFile(fmt.Sprintf("/proc/%d/status", p.cmd.Process.Pid)))), "\n") {
		f := strings.Fields(l)
		if len(f) == 3 && f[0] == "VmRSS:" {
			now = must(strconv.ParseFloat(f[1], 64)) / 1024
		} else if len(f) == 3 && f[0] == "VmHWM:" {
			peak = must(strconv.ParseFloat(f[1], 64)) / 1024
		}
	}
	return now, peak
}

func call[T any](p *process, route string, req any) T {
	var out T
	check(p.c.Call(context.Background(), route, req, &out))
	return out
}

func (p *process) register(label string) string {
	return call[localapi.RegisterResp](p, "register", localapi.RegisterReq{Harness: "bench", Label: label, Cwd: "/work"}).Agent.ID
}

func (p *process) seen(agent string, es []localapi.Entry) {
	q := localapi.SeenReq{Agent: agent}
	for _, e := range es {
		q.Entries = append(q.Entries, localapi.SeenEntry{Key: e.Key, Version: e.Version})
	}
	call[localapi.SeenResp](p, "seen", q)
}

// profiled reports whether SCALE_PROFILE names what, and starts a profile then.
func (p *process) profiled(what string) (end func()) {
	dir := os.Getenv("SCALE_PROFILE")
	if dir == "" {
		return func() {}
	}
	path := filepath.Join(dir, strings.ReplaceAll(what, " ", "-")+".pprof")
	p.ask("profile " + path)
	return func() { p.ask("profile") }
}

// row measures fn n times and prints a line of the table.
func (p *process) row(what string, n int, fn func(i int)) {
	fn(0)
	end := p.profiled(what)
	before, _ := p.usage()
	took := make([]time.Duration, n)
	for i := range n {
		at := time.Now()
		fn(i + 1)
		took[i] = time.Since(at)
		if i >= 4 && time.Since(at)*time.Duration(n-i) > 20*time.Second {
			took = took[:i+1] // slow enough to say so with fewer
			break
		}
	}
	after, _ := p.usage()
	end()
	slices.Sort(took)
	fmt.Printf("| %s | %.1f | %.1f | %.1f |\n", what, ms(took[len(took)/2]), ms(took[len(took)-1]), ms(after-before)/float64(len(took)))
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// page is a client of the daemon's web page.
type page struct{ addr, token string }

func (p *process) page() page {
	link := call[localapi.UIResp](p, "ui", localapi.Empty{}).URL
	addr, code, _ := strings.Cut(strings.TrimPrefix(link, "http://"), "/#c=")
	r := must(http.NewRequest("POST", "http://"+addr+"/api/session", bytes.NewReader(must(json.Marshal(map[string]string{"code": code})))))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "http://"+addr)
	resp := must(http.DefaultClient.Do(r))
	defer resp.Body.Close()
	var out struct{ Session string }
	check(json.NewDecoder(resp.Body).Decode(&out))
	return page{addr, out.Session}
}

func (g page) get(path string) []byte {
	r := must(http.NewRequest("GET", "http://"+g.addr+path, nil))
	r.Header.Set("Authorization", "Bearer "+g.token)
	resp := must(http.DefaultClient.Do(r))
	defer resp.Body.Close()
	b := must(io.ReadAll(resp.Body))
	if resp.StatusCode != http.StatusOK {
		panic(fmt.Sprintf("%s: %s", path, b))
	}
	return b
}

// connect lets the machines find each other. Machine 0 to dialable-1 listen; the
// addresses are those of an invite, the only ones on loopback that a2p2 dials.
func (w *world) connect(dialable int) {
	ctx := context.Background()
	ports := make([]string, w.machines)
	for i := range dialable {
		ln := must(net.Listen("tcp", "127.0.0.1:0"))
		ports[i] = ln.Addr().String()
		defer ln.Close()
	}
	for i := range w.machines {
		w.open(i, func(st *store.Store, _ *node.Rooms, s *node.Surface) {
			n := node.Network{State: node.NetworkOutbound}
			if i < dialable {
				n = node.Network{State: node.NetworkOn, Listen: ports[i]}
			}
			must(s.SetNetwork(ctx, n))
			for k := range dialable {
				if k == i {
					continue
				}
				id := core.HashHex(fmt.Append(nil, i, k))
				_, _, err := st.AddJoin(ctx, store.Join{Invite: id, Room: w.rooms[0].id, Label: "room0000", Role: "member", History: true,
					Admin: w.ids[k].NodeID(), Addrs: []string{ports[k]}, Expires: w.began, Created: w.began})
				check(err)
				check(st.EndJoin(ctx, id, store.JoinSigned, "", w.began))
			}
		})
	}
}
