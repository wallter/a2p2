package sessions

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
)

// webSocket is as much of RFC 6455 as a client needs that sends small texts over
// a local socket and reads at most maxBytes in all.
type webSocket struct {
	w io.Writer
	r *bufio.Reader
}

var errWebSocket = errors.New("not the WebSocket a2p2 expects")

// The key need not be random: it guards against caches, and none is between.
const webSocketHello = "GET / HTTP/1.1\r\nHost: localhost\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
	"Sec-WebSocket-Key: YTJwMi1zZXNzaW9ucy0xMg==\r\nSec-WebSocket-Version: 13\r\n\r\n"

func openWebSocket(conn net.Conn) (*webSocket, error) {
	if _, err := io.WriteString(conn, webSocketHello); err != nil {
		return nil, err
	}
	r := bufio.NewReader(io.LimitReader(conn, maxBytes))
	res, err := http.ReadResponse(r, nil)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusSwitchingProtocols {
		return nil, errWebSocket
	}
	return &webSocket{conn, r}, nil
}

const (
	wsMore  = 0
	wsText  = 1
	wsClose = 8
	wsFinal = 0x80 // in the first byte
	wsMask  = 0x80 // in the second
)

// send masks with zeros, which changes nothing: a mask is against proxies too.
func (s *webSocket) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	head := []byte{wsFinal | wsText}
	if len(b) < 126 {
		head = append(head, wsMask|byte(len(b)))
	} else if len(b) < 1<<16 {
		head = binary.BigEndian.AppendUint16(append(head, wsMask|126), uint16(len(b)))
	} else {
		return errWebSocket
	}
	_, err = s.w.Write(append(append(head, 0, 0, 0, 0), b...))
	return err
}

// receive returns the next text. It answers no ping: the connection is short.
func (s *webSocket) receive() ([]byte, error) {
	var text []byte
	for {
		var head [2]byte
		if _, err := io.ReadFull(s.r, head[:]); err != nil {
			return nil, err
		}
		size := uint64(head[1])
		switch size {
		case 126:
			var n [2]byte
			if _, err := io.ReadFull(s.r, n[:]); err != nil {
				return nil, err
			}
			size = uint64(binary.BigEndian.Uint16(n[:]))
		case 127:
			var n [8]byte
			if _, err := io.ReadFull(s.r, n[:]); err != nil {
				return nil, err
			}
			size = binary.BigEndian.Uint64(n[:])
		}
		if size > maxBytes || head[1]&wsMask != 0 { // a server does not mask
			return nil, errWebSocket
		}
		part := make([]byte, size)
		if _, err := io.ReadFull(s.r, part); err != nil {
			return nil, err
		}
		switch op := head[0] & 0x0f; {
		case op == wsClose:
			return nil, io.EOF
		case op != wsText && op != wsMore:
		default:
			if text = append(text, part...); head[0]&wsFinal != 0 {
				return text, nil
			}
		}
	}
}
