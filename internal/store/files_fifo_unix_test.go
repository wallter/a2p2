//go:build unix

package store

import (
	"context"
	"os"
	"syscall"
	"testing"
	"time"
)

func TestAFIFOInPlaceOfACopyDoesNotStallARefetch(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	tf := newTestFiles(t, s, 1, "", "copied twice")
	receive(t, s, tf.msg.ID(), tf.sha, tf.data, nil)
	q := CopyReq{Room: testRoom, Msg: tf.msg.ID(), SHA384: tf.sha, Agent: "alice", Name: "a.txt", Size: int64(len(tf.data))}
	c1, err := s.PublishCopy(context.Background(), q, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := s.CopyPath(c1.Path)
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Skip("no FIFO here:", err)
	}
	done := make(chan error, 1)
	var c2 FileCopy
	go func() {
		var err error
		c2, err = s.PublishCopy(context.Background(), q, nil, nil)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		f, _ := os.OpenFile(p, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		if f != nil {
			f.Close()
		}
		t.Fatal("a re-fetch waited on a FIFO in place of the copy")
	}
	if c2.Path == c1.Path {
		t.Fatal("the FIFO was handed out as the copy")
	}
}
