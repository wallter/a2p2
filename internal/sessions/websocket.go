package sessions

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

// webSocket is as much of RFC 6455 as a client needs that sends small texts over
// a local socket. It reads at most maxBytes in all, unless wait gives it more.
type webSocket struct {
	conn net.Conn
	left *io.LimitedReader // what may still be read
	r    *bufio.Reader     // of left

	sending sync.Mutex
}

// maxSkipped bounds a text that is read only to get past it.
const maxSkipped = 64 * maxBytes

var errWebSocket = errors.New("not the WebSocket a2p2 expects")

// The key need not be random: it guards against caches, and none is between.
const webSocketHello = "GET / HTTP/1.1\r\nHost: localhost\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
	"Sec-WebSocket-Key: YTJwMi1zZXNzaW9ucy0xMg==\r\nSec-WebSocket-Version: 13\r\n\r\n"

func openWebSocket(conn net.Conn) (*webSocket, error) {
	if _, err := io.WriteString(conn, webSocketHello); err != nil {
		return nil, err
	}
	left := &io.LimitedReader{R: conn, N: maxBytes}
	r := bufio.NewReader(left)
	res, err := http.ReadResponse(r, nil)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusSwitchingProtocols {
		return nil, errWebSocket
	}
	return &webSocket{conn: conn, left: left, r: r}, nil
}

const (
	wsMore  = 0
	wsText  = 1
	wsClose = 8
	wsPing  = 9
	wsPong  = 10
	wsFinal = 0x80 // in the first byte
	wsMask  = 0x80 // in the second
)

func (s *webSocket) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.write(wsText, b)
}

// write masks with zeros, which changes nothing: a mask is against proxies too.
func (s *webSocket) write(op byte, b []byte) error {
	head := []byte{wsFinal | op}
	if len(b) < 126 {
		head = append(head, wsMask|byte(len(b)))
	} else if len(b) < 1<<16 {
		head = binary.BigEndian.AppendUint16(append(head, wsMask|126), uint16(len(b)))
	} else {
		return errWebSocket
	}
	s.sending.Lock()
	defer s.sending.Unlock()
	if err := s.conn.SetWriteDeadline(time.Now().Add(askFor)); err != nil {
		return err
	}
	_, err := s.conn.Write(append(append(head, 0, 0, 0, 0), b...))
	return err
}

// wait is for a connection that stays: it says whether something came before
// until (zero: no limit), and then gives receive the bytes and the time for one
// text.
func (s *webSocket) wait(until time.Time) (bool, error) {
	s.left.N = maxSkipped
	if err := s.conn.SetReadDeadline(until); err != nil {
		return false, err
	}
	_, err := s.r.Peek(1)
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, s.conn.SetReadDeadline(time.Now().Add(askFor))
}

// receive returns the next text, or nothing for one longer than maxBytes.
func (s *webSocket) receive() ([]byte, error) {
	var text []byte
	long := false
	for {
		op, final, size, err := s.head()
		if err != nil {
			return nil, err
		}
		isText := op == wsText || op == wsMore
		if long = long || isText && uint64(len(text))+size > maxBytes; long && isText {
			text = nil
			if _, err := io.CopyN(io.Discard, s.r, int64(size)); err != nil {
				return nil, err
			}
			if final {
				return nil, nil
			}
			continue
		}
		if size > maxBytes {
			return nil, errWebSocket
		}
		part := make([]byte, size)
		if _, err := io.ReadFull(s.r, part); err != nil {
			return nil, err
		}
		switch {
		case op == wsClose:
			return nil, io.EOF
		case op == wsPing:
			if err := s.write(wsPong, part); err != nil {
				return nil, err
			}
		case isText:
			if text = append(text, part...); final {
				return text, nil
			}
		}
	}
}

func (s *webSocket) head() (op byte, final bool, size uint64, err error) {
	var b [8]byte
	if _, err = io.ReadFull(s.r, b[:2]); err != nil {
		return 0, false, 0, err
	}
	op, final, size = b[0]&0x0f, b[0]&wsFinal != 0, uint64(b[1])
	switch size {
	case 126:
		_, err = io.ReadFull(s.r, b[:2])
		size = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		_, err = io.ReadFull(s.r, b[:])
		size = binary.BigEndian.Uint64(b[:])
	default:
		if size&wsMask != 0 { // a server does not mask
			err = errWebSocket
		}
	}
	if err == nil && size > uint64(s.left.N)+uint64(s.r.Buffered()) {
		err = errWebSocket
	}
	return op, final, size, err
}
