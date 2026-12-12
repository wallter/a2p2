//go:build bench

package bench

import (
	"context"
	"crypto/rand"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// slowLink forwards TCP to target, moving at most rate bytes a second
// towards the dialler over all connections (0: no limit), and counts them.
type slowLink struct {
	addr  string
	moved atomic.Int64
}

func newSlowLink(t testing.TB, addr, target string, rate int64) *slowLink {
	t.Helper()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	l := &slowLink{addr: addr}
	tokens := make(chan struct{})
	const piece = 16 << 10
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	if rate > 0 {
		tick := time.NewTicker(time.Duration(float64(piece) / float64(rate) * float64(time.Second)))
		t.Cleanup(tick.Stop)
		go func() {
			for {
				select {
				case <-done:
					return
				case <-tick.C:
					select {
					case tokens <- struct{}{}:
					case <-done:
						return
					}
				}
			}
		}()
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				up, err := net.Dial("tcp", target)
				if err != nil {
					return
				}
				defer up.Close()
				go func() { _, _ = io.Copy(up, c); up.Close() }()
				buf := make([]byte, piece)
				for {
					n, err := up.Read(buf)
					if n > 0 {
						if rate > 0 {
							select {
							case <-tokens:
							case <-done:
								return
							}
						}
						l.moved.Add(int64(n))
						if _, werr := c.Write(buf[:n]); werr != nil {
							return
						}
					}
					if err != nil {
						return
					}
				}
			}()
		}
	}()
	return l
}

// sendFile has agent on p send one file of size random bytes to room,
// approved as the person does; it returns the hash and how long the
// staging and the approval took.
func (p *proc) sendFile(agent, room string, size int64) (sha string, staged, approved time.Duration) {
	p.t.Helper()
	path := filepath.Join(p.t.TempDir(), fmt.Sprintf("data-%d.bin", size))
	f, err := os.Create(path)
	if err != nil {
		p.t.Fatal(err)
	}
	h := sha512.New384()
	if _, err := io.CopyN(io.MultiWriter(f, h), rand.Reader, size); err != nil {
		p.t.Fatal(err)
	}
	f.Close()
	start := time.Now()
	w := call[localapi.SendFilesResp](p.t, p.c, "send", localapi.SendReq{Agent: agent, Room: room, Text: "a file", Files: []string{path}})
	staged = time.Since(start)
	for _, q := range call[localapi.RequestsResp](p.t, p.c, "requests", localapi.Empty{}).Requests {
		if q.ID == w.Request {
			start = time.Now()
			call[localapi.ConfirmResp](p.t, p.c, "confirm", localapi.ConfirmReq{ID: q.ID, Text: q.Text, Approve: true, Terms: q.Terms})
			return hex.EncodeToString(h.Sum(nil)), staged, time.Since(start)
		}
	}
	p.t.Fatal("no request")
	return "", 0, 0
}

// shown waits until agent was shown a message listing sha.
func (p *proc) shown(agent, room, sha string) {
	p.t.Helper()
	eventually(p.t, "the file list", func() bool {
		for _, e := range call[localapi.Entries](p.t, p.c, "history", localapi.HistoryReq{Room: room, Agent: agent}).Entries {
			for _, f := range e.Files {
				if f.SHA384 == sha {
					return true
				}
			}
		}
		return false
	})
}

// M10: a file from a machine that listens to one that only dials out:
// at the speed of loopback, then over a link of 2.5 MB/s (20 Mbit/s) as an
// agent fetches it, with no wait and with the longest. The bytes the link
// carried show what was sent more than once.
func TestM10Files(t *testing.T) {
	const mib = 1 << 20
	for _, c := range []struct {
		name  string
		rate  int64
		size  int64
		wait  time.Duration
		tries int
	}{
		{"loopback 1 MiB", 0, mib, 2 * time.Minute, 1},
		{"loopback 64 MiB", 0, 64 * mib, 2 * time.Minute, 1},
		{"loopback 256 MiB", 0, 256 * mib, 2 * time.Minute, 1},
		{"20 Mbit/s 16 MiB, no wait", 2_500_000, 16 * mib, 0, 10},
		{"20 Mbit/s 16 MiB, wait 120 s", 2_500_000, 16 * mib, 2 * time.Minute, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			at, via := fmt.Sprintf("127.0.0.1:%d", freePort(t)), fmt.Sprintf("127.0.0.1:%d", freePort(t))
			link := newSlowLink(t, via, at, c.rate)
			a, b := startDaemonAt(t, "alpha", via), startDaemon(t, "beta")
			a.setNet("on", at)
			b.setNet("outbound", "")
			room := call[localapi.Room](t, a.c, "room/create", localapi.RoomReq{Room: "bench"}).ID
			join(t, a, b, room)
			ann, bea := a.agent("ann"), b.agent("bea")
			sha, staged, approved := a.sendFile(ann, room, c.size)
			b.shown(bea, room, sha)
			before, start, l := link.moved.Load(), time.Now(), &lat{}
			var r localapi.FetchResp
			n := 0
			for n < c.tries && r.State != node.FetchHere {
				n++
				s := time.Now()
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
				if err := b.c.Call(ctx, "fetch", localapi.FetchReq{Agent: bea, Room: room, SHA384: sha, WaitMS: c.wait.Milliseconds()}, &r); err != nil {
					t.Fatal(err)
				}
				cancel()
				l.add(time.Since(s))
				if r.State != node.FetchHere {
					time.Sleep(time.Second) // an agent that asks again soon
				}
			}
			d := time.Since(start)
			result(t, "M10 fetch", c.name, l, 0, "")
			note("%s: %s after %d calls in %.2f s, %.0f MB/s; the link carried %.2f times the file; staging %.2f s, approval %.2f s", c.name, r.State, n,
				d.Seconds(), float64(c.size)/1e6/d.Seconds(), float64(link.moved.Load()-before)/float64(c.size), staged.Seconds(), approved.Seconds())
		})
	}
}
