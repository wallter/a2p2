package peer

import (
	"io"
	"math/rand/v2"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// proxy is a line between two computers that can be slow, silent or faulty.
type proxy struct {
	addr   string
	target atomic.Value // string
	rate   atomic.Int64 // bytes a second for all connections together, each way; 0 is no limit
	silent atomic.Bool  // takes bytes and passes none on
	faults atomic.Int64 // one chunk in so many is delayed, lost, repeated, swapped with the next, or ends the connection
	bytes  atomic.Int64
	dials  atomic.Int64

	mu    sync.Mutex
	free  [2]time.Time
	conns map[net.Conn]bool
}

func newProxy(t *testing.T, target string) *proxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &proxy{addr: ln.Addr().String(), conns: map[net.Conn]bool{}}
	p.target.Store(target)
	t.Cleanup(func() { ln.Close(); p.cut() })
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			p.dials.Add(1)
			out, err := net.Dial("tcp", p.target.Load().(string))
			if err != nil {
				in.Close()
				continue
			}
			p.mu.Lock()
			p.conns[in], p.conns[out] = true, true
			p.mu.Unlock()
			go p.pump(in, out, 0)
			go p.pump(out, in, 1)
		}
	}()
	return p
}

// cut ends every connection.
func (p *proxy) cut() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for c := range p.conns {
		c.Close()
		delete(p.conns, c)
	}
}

// wait keeps chunks of n bytes to the line's rate, in the order they came.
func (p *proxy) wait(n, way int) {
	rate := p.rate.Load()
	if rate == 0 {
		return
	}
	p.mu.Lock()
	now := time.Now()
	if p.free[way].Before(now) {
		p.free[way] = now
	}
	p.free[way] = p.free[way].Add(time.Duration(n) * time.Second / time.Duration(rate))
	at := p.free[way]
	p.mu.Unlock()
	time.Sleep(time.Until(at))
}

func (p *proxy) pump(from, to net.Conn, way int) {
	defer from.Close()
	defer to.Close()
	var kept []byte
	for {
		b := make([]byte, 4096)
		n, err := from.Read(b)
		if n > 0 && !p.silent.Load() {
			p.bytes.Add(int64(n))
			p.wait(n, way)
			out := append([]byte{}, b[:n]...)
			if f := p.faults.Load(); f > 0 && rand.Int64N(f) == 0 {
				switch rand.IntN(5) {
				case 0:
					time.Sleep(time.Duration(rand.IntN(200)) * time.Millisecond)
				case 1:
					out = nil
				case 2:
					out = append(out, out...)
				case 3:
					kept, out = out, nil
				case 4:
					return
				}
			} else if kept != nil {
				out, kept = append(out, kept...), nil
			}
			if _, werr := to.Write(out); werr != nil {
				return
			}
		}
		if err != nil {
			if err != io.EOF {
				return
			}
			return
		}
	}
}
