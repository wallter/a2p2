package main

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func readFromPipe(t *testing.T, write func(w io.Writer)) (text, stdout, stderr string) {
	t.Helper()
	oldIn, oldOut, oldErr, oldTerm, oldAfter := os.Stdin, os.Stdout, os.Stderr, terminal, stdinNoticeAfter
	t.Cleanup(func() {
		os.Stdin, os.Stdout, os.Stderr, terminal, stdinNoticeAfter = oldIn, oldOut, oldErr, oldTerm, oldAfter
	})
	in, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	outR, outW, _ := os.Pipe()
	errR, errW, _ := os.Pipe()
	os.Stdin, os.Stdout, os.Stderr = in, outW, errW
	terminal = func() bool { return false }
	stdinNoticeAfter = 20 * time.Millisecond
	go func() {
		write(inW)
		inW.Close()
	}()
	text, _, err = readSendText("", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	outW.Close()
	errW.Close()
	out, _ := io.ReadAll(outR)
	said, _ := io.ReadAll(errR)
	return text, string(out), string(said)
}

func TestSendWaitingOnAnIdlePipeSaysSoOnStderrAndStillSendsWhatArrives(t *testing.T) {
	text, out, said := readFromPipe(t, func(w io.Writer) {
		time.Sleep(200 * time.Millisecond)
		io.WriteString(w, "late text\n")
	})
	if text != "late text" || out != "" || !strings.Contains(said, "reading the text from standard input") || strings.Count(said, "\n") != 1 {
		t.Fatalf("text %q, stdout %q, stderr %q", text, out, said)
	}
}

func TestSendWithPipedTextSaysNothingAboutStandardInput(t *testing.T) {
	text, out, said := readFromPipe(t, func(w io.Writer) { io.WriteString(w, "hello\n") })
	if text != "hello" || out != "" || said != "" {
		t.Fatalf("text %q, stdout %q, stderr %q", text, out, said)
	}
}
