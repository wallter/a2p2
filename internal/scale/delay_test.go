//go:build scale

package scale

import (
	"net"
	"os"
	"strconv"
	"time"
)

// delay is SCALE_DELAY_MS, what each way between two machines takes.
func delay() time.Duration {
	n, _ := strconv.Atoi(os.Getenv("SCALE_DELAY_MS"))
	return time.Duration(n) * time.Millisecond
}

// delayedConn is an accepted connection whose data takes a while both ways.
type delayedConn struct {
	net.Conn // the near end of a pipe
	far      net.Conn
}

func (c delayedConn) LocalAddr() net.Addr  { return c.far.LocalAddr() }
func (c delayedConn) RemoteAddr() net.Addr { return c.far.RemoteAddr() }

func delayed(far net.Conn, d time.Duration) net.Conn {
	near, pipe := net.Pipe()
	// The caller's connect was answered at once: its round trip is added here.
	go carry(far, pipe, d, time.Now().Add(3*d))
	go carry(pipe, far, d, time.Time{})
	return delayedConn{near, far}
}

type parcel struct {
	due  time.Time
	data []byte
}

// carry writes to one connection what it read from the other d earlier, and
// nothing before the time first.
func carry(from, to net.Conn, d time.Duration, first time.Time) {
	way := make(chan parcel, 4096)
	go func() {
		defer to.Close()
		defer from.Close()
		for p := range way {
			time.Sleep(time.Until(p.due))
			if _, err := to.Write(p.data); err != nil {
				break
			}
		}
		for range way { // so that the reader ends
		}
	}()
	defer close(way)
	for {
		b := make([]byte, 64<<10)
		n, err := from.Read(b)
		if n > 0 {
			due := time.Now().Add(d)
			if due.Before(first) {
				due = first
			}
			way <- parcel{due, b[:n]}
		}
		if err != nil {
			return
		}
	}
}
