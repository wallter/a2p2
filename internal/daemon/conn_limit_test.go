package daemon

import (
	"net"
	"testing"
	"time"
)

func TestConnLimitListenerCapsAndUnblocksOnClose(t *testing.T) {
	rawLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln := newConnLimitListener(rawLn, 2)
	defer ln.Close()

	accepted := make(chan net.Conn, 4)
	errCh := make(chan error, 1)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				errCh <- err
				return
			}
			accepted <- c
		}
	}()

	c1, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c1.Close()
	s1 := <-accepted

	c2, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	s2 := <-accepted

	// Third connection must wait while 2 slots are held.
	c3, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c3.Close()
	select {
	case sc := <-accepted:
		sc.Close()
		t.Fatal("accepted 3rd connection past limit 2")
	case <-time.After(100 * time.Millisecond):
	}

	// Closing s1 frees a slot so c3 is accepted.
	_ = s1.Close()
	select {
	case s3 := <-accepted:
		defer s3.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("3rd connection not accepted after freeing slot")
	}

	// Closing listener while all 2 slots are still held must unblock Accept cleanly.
	_ = ln.Close()
	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("expected non-nil error after Close")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Accept deadlocked when Close called at full capacity")
	}
	_ = s2.Close()
}
