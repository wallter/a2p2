package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
	"github.com/wallter/a2p2/internal/wire"
)

const (
	secretChildMode = "A2P2_TEST_SECRET_CHILD"
	secretChildVar  = "A2P2_TEST_SECRET_VAR"
	theSecret       = "s3cr3t-value/with+odd=chars&more"
)

func secretChild(mode string) {
	v := os.Getenv(os.Getenv(secretChildVar))
	switch mode {
	case "echo":
		fmt.Fprintln(os.Stdout, "token="+v)
		fmt.Fprintln(os.Stderr, "err="+v)
	case "b64":
		fmt.Fprintln(os.Stdout, "b64="+base64.StdEncoding.EncodeToString([]byte(v)))
		fmt.Fprintln(os.Stdout, "url="+base64.RawURLEncoding.EncodeToString([]byte(v)))
		fmt.Fprintln(os.Stdout, "q="+url.QueryEscape(v))
	case "trimmed":
		fmt.Fprintln(os.Stdout, "token="+strings.TrimSpace(v)+"|")
	case "len":
		fmt.Fprintln(os.Stdout, len(v))
	case "split":
		h := len(v) / 2
		os.Stdout.WriteString("a:" + v[:h])
		time.Sleep(50 * time.Millisecond)
		os.Stdout.WriteString(v[h:] + ":b\n")
	case "sleep":
		fmt.Println("started")
		time.Sleep(time.Minute)
	case "exit":
		fmt.Println("bye")
		os.Exit(7)
	case "stdin":
		b, _ := io.ReadAll(os.Stdin)
		fmt.Println("got " + string(b))
	}
}

func secretDaemon(t *testing.T) (*daemonForCLI, *surfacetest.Pair) {
	t.Helper()
	inShell(t, nil)
	p := surfacetest.NewSecretPair(t)
	return &daemonForCLI{s: p.Here.S, rooms: p.Here.Rooms, cl: p.Here.C}, p
}

func sendSecret(t *testing.T, d *daemonForCLI, p *surfacetest.Pair, data string, extra ...string) (string, error) {
	t.Helper()
	args := append([]string{"send", "--as", "alice", "--room", p.Room, "--to-machine", p.Far.ID}, extra...)
	out, _, err := d.run(t, false, data, "secret", args...)
	return out, err
}

func idsOf(t *testing.T, out string) (msg, secret string) {
	t.Helper()
	for _, l := range strings.Split(out, "\n") {
		if v, ok := strings.CutPrefix(l, "message "); ok {
			msg = v
		}
		if v, ok := strings.CutPrefix(l, "secret "); ok {
			secret = v
		}
	}
	if msg == "" || secret == "" {
		t.Fatalf("no ids in %q", out)
	}
	return msg, secret
}

func TestSecretSendThenListShowsTheEntryAndNeverTheBytes(t *testing.T) {
	d, p := secretDaemon(t)
	out, err := sendSecret(t, d, p, theSecret, "--ttl", "10m")
	if err != nil {
		t.Fatal(err)
	}
	msg, secret := idsOf(t, out)
	if strings.Contains(out, theSecret) {
		t.Fatalf("send echoed the secret: %q", out)
	}
	list, _, err := d.run(t, false, "", "secret", "list")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{msg, "author", "ROOM", "team", p.Far.ID[:8]} {
		if !strings.Contains(list, w) {
			t.Errorf("list lacks %q:\n%s", w, list)
		}
	}
	js, _, err := d.run(t, false, "", "secret", "list", "--json")
	if err != nil || strings.Contains(js, theSecret) || strings.Contains(js, base64.StdEncoding.EncodeToString([]byte(theSecret))) || !strings.Contains(js, secret) {
		t.Fatalf("json list: %q %v", js, err)
	}
	hist, _, err := d.run(t, false, "", "history", "--as", "alice", "--room", p.Room)
	if err != nil || strings.Contains(hist, theSecret) || !strings.Contains(hist, "secret for 1 machine(s)") {
		t.Fatalf("the room's record: %q %v", hist, err)
	}
}

func TestSecretSendIsRefusedWhenSecretsAreOff(t *testing.T) {
	inShell(t, nil)
	d := newDaemonForCLI(t)
	_, _, err := d.run(t, false, "x", "secret", "send", "--as", "alice", "--room", "team", "--room-members")
	if err == nil || !strings.Contains(err.Error(), "secrets are off") {
		t.Fatalf("send with secrets off: %v", err)
	}
}

func TestSecretSendRefusesBadInputBeforeAnyCall(t *testing.T) {
	d, p := secretDaemon(t)
	long := strings.Repeat("a", wire.SecretMaxBytes+1)
	for name, c := range map[string]struct {
		args  []string
		in    string
		term  bool
		usage bool
	}{
		"a terminal":                     {[]string{"--to-machine", p.Far.ID}, "", true, true},
		"empty stdin":                    {[]string{"--to-machine", p.Far.ID}, "", false, true},
		"over the cap":                   {[]string{"--to-machine", p.Far.ID}, long, false, false},
		"over the cap by one newline":    {[]string{"--to-machine", p.Far.ID}, long[:wire.SecretMaxBytes] + "\nmore", false, false},
		"no target":                      {nil, "x", false, true},
		"both targets":                   {[]string{"--to-machine", p.Far.ID, "--room-members"}, "x", false, true},
		"a long lifetime":                {[]string{"--to-machine", p.Far.ID, "--ttl", "25h"}, "x", false, true},
		"a lifetime under a millisecond": {[]string{"--to-machine", p.Far.ID, "--ttl", "1ns"}, "x", false, true},
		"a zero lifetime":                {[]string{"--to-machine", p.Far.ID, "--ttl", "0s"}, "x", false, true},
	} {
		args := append([]string{"send", "--as", "alice", "--room", p.Room}, c.args...)
		_, _, err := d.run(t, c.term, c.in, "secret", args...)
		if err == nil || c.usage && !errors.Is(err, errUsage) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if l, _, _ := d.run(t, false, "", "secret", "list"); !strings.Contains(l, "No secrets") {
		t.Fatalf("a refused send left an entry: %s", l)
	}
}

func TestSecretSendToAnUnknownMachineIsRefusedAndStoresNoCarrier(t *testing.T) {
	d, p := secretDaemon(t)
	args := []string{"send", "--as", "alice", "--room", p.Room, "--to-machine", strings.Repeat("0", 64)}
	_, _, err := d.run(t, false, "x", "secret", args...)
	if err == nil || !strings.Contains(err.Error(), "is not one machine of the room") {
		t.Fatalf("a machine that is not in the room: %v", err)
	}
	if l, _, _ := d.run(t, false, "", "secret", "list"); !strings.Contains(l, "No secrets") {
		t.Fatalf("the refusal left an entry: %s", l)
	}
	hist, _, err := d.run(t, false, "", "history", "--as", "alice", "--room", p.Room)
	if err != nil || strings.Contains(hist, "secret for") {
		t.Fatalf("the refusal stored a carrier: %q %v", hist, err)
	}
}

func TestSecretSendToTheRoomsMembersNamesEveryOtherMachineAndNotTheSender(t *testing.T) {
	d, p := secretDaemon(t)
	out, _, err := d.run(t, false, theSecret, "secret", "send", "--as", "alice", "--room", p.Room, "--room-members")
	if err != nil {
		t.Fatal(err)
	}
	list, _, err := d.run(t, false, "", "secret", "list")
	if err != nil || !strings.Contains(list, p.Far.ID[:8]) || strings.Contains(list, p.Here.ID[:8]) || !strings.Contains(out, "secret ") {
		t.Fatalf("recipients: %q %q %v", out, list, err)
	}
}

func TestSecretRevokeRepeatedAfterSuccessReportsAlreadyWithdrawnForEveryIdKind(t *testing.T) {
	d, p := secretDaemon(t)
	kinds := map[string]func(msg, secret string) string{
		"a full message id":   func(msg, _ string) string { return msg },
		"a message id prefix": func(msg, _ string) string { return msg[:8] },
		"a secret id":         func(_, secret string) string { return secret },
		"a secret id prefix":  func(_, secret string) string { return secret[:8] },
	}
	for name, ref := range kinds {
		out, err := sendSecret(t, d, p, theSecret)
		if err != nil {
			t.Fatal(err)
		}
		id := ref(idsOf(t, out))
		first, _, err := d.run(t, false, "", "secret", "revoke", "--as", "alice", id)
		if err != nil || !strings.Contains(first, "withdrew") || strings.Contains(first, "already withdrawn") {
			t.Fatalf("%s: first revoke %q %v", name, first, err)
		}
		again, _, err := d.run(t, false, "", "secret", "revoke", "--as", "alice", id)
		if err != nil || !strings.Contains(again, "already withdrawn") {
			t.Errorf("%s: retry %q %v", name, again, err)
		}
	}
}

func TestSecretRevokeWithdrawsTheMessageAndDropsTheCopy(t *testing.T) {
	d, p := secretDaemon(t)
	out, err := sendSecret(t, d, p, theSecret)
	if err != nil {
		t.Fatal(err)
	}
	msg, secret := idsOf(t, out)
	rv, _, err := d.run(t, false, "", "secret", "revoke", "--as", "alice", secret)
	if err != nil || !strings.Contains(rv, "withdrew") {
		t.Fatalf("revoke: %q %v", rv, err)
	}
	if l, _, _ := d.run(t, false, "", "secret", "list"); !strings.Contains(l, "No secrets") {
		t.Fatalf("still listed: %s", l)
	}
	if _, _, err := d.run(t, false, "", "secret", "exec", "--as", "alice", "--env", "X", msg, "--", os.Args[0]); err == nil {
		t.Fatal("exec after revoke")
	}
	again, _, err := d.run(t, false, "", "secret", "revoke", "--as", "alice", msg)
	if err != nil || !strings.Contains(again, "already withdrawn") {
		t.Fatalf("a second revoke is reported and succeeds: %q %v", again, err)
	}
	hist, _, err := d.run(t, false, "", "history", "--as", "alice", "--room", p.Room)
	if err != nil || strings.Contains(hist, "secret for 1 machine(s)") {
		t.Fatalf("the carrying message is still shown: %q %v", hist, err)
	}
}

func execSecret(t *testing.T, d *daemonForCLI, ref, mode string, extra ...string) (string, string, error) {
	t.Helper()
	t.Setenv(secretChildMode, mode)
	t.Setenv(secretChildVar, "TOKEN")
	args := append([]string{"exec", "--as", "alice", ref, "--env", "TOKEN"}, extra...)
	args = append(args, "--", os.Args[0])
	return d.run(t, false, "", "secret", args...)
}

func TestSecretExecPutsTheSecretInTheEnvironmentAndMasksItInBothStreams(t *testing.T) {
	d, p := secretDaemon(t)
	out, err := sendSecret(t, d, p, theSecret)
	if err != nil {
		t.Fatal(err)
	}
	msg, secret := idsOf(t, out)
	for _, ref := range []string{msg, secret} {
		so, se, err := execSecret(t, d, ref, "echo")
		if err != nil || so != "token=[secret]\n" || se != "err=[secret]\n" {
			t.Fatalf("exec %s: %q %q %v", ref, so, se, err)
		}
	}
	so, _, err := execSecret(t, d, msg, "b64")
	if err != nil || strings.Contains(so, base64.StdEncoding.EncodeToString([]byte(theSecret))) || strings.Contains(so, url.QueryEscape(theSecret)) ||
		strings.Contains(so, base64.RawURLEncoding.EncodeToString([]byte(theSecret))) || strings.Count(so, secretMask) != 3 {
		t.Fatalf("encoded forms: %q %v", so, err)
	}
	so, _, err = execSecret(t, d, msg, "split")
	if err != nil || so != "a:[secret]:b\n" {
		t.Fatalf("a secret split across two writes: %q %v", so, err)
	}
}

func TestSecretExecPassesTheChildsExitCodeAndRefusesABadVariableName(t *testing.T) {
	d, p := secretDaemon(t)
	out, err := sendSecret(t, d, p, theSecret)
	if err != nil {
		t.Fatal(err)
	}
	msg, _ := idsOf(t, out)
	so, _, err := execSecret(t, d, msg, "exit")
	var ce childExit
	if !errors.As(err, &ce) || ce != 7 || exitCode(err) != 7 || so != "bye\n" {
		t.Fatalf("exit code: %q %v", so, err)
	}
	for _, name := range []string{"1BAD", "A-B", "", "A B"} {
		_, _, err := d.run(t, false, "", "secret", "exec", "--as", "alice", msg, "--env", name, "--", os.Args[0])
		if !errors.Is(err, errUsage) {
			t.Errorf("--env %q: %v", name, err)
		}
	}
	if _, _, err := d.run(t, false, "", "secret", "exec", "--as", "alice", msg, "--env", "X"); !errors.Is(err, errUsage) {
		t.Errorf("no command: %v", err)
	}
}

func TestSecretExecRefusesASecretHoldingANulByte(t *testing.T) {
	d, p := secretDaemon(t)
	out, err := sendSecret(t, d, p, "a\x00b")
	if err != nil {
		t.Fatal(err)
	}
	msg, _ := idsOf(t, out)
	if _, _, err := execSecret(t, d, msg, "echo"); !errors.Is(err, errSecretNul) {
		t.Fatalf("exec with a NUL: %v", err)
	}
}

func TestTheScrubberMasksEveryFormWhereverTheWritesSplit(t *testing.T) {
	t.Parallel()
	secret := []byte(theSecret)
	forms := node.SecretForms(secret)
	for _, form := range forms {
		text := "before " + string(form) + " middle " + string(form) + string(form) + " after"
		want := "before [secret] middle [secret][secret] after"
		for chunk := 1; chunk <= len(text); chunk++ {
			var out strings.Builder
			s := newScrubber(&out, forms)
			for i := 0; i < len(text); i += chunk {
				s.Write([]byte(text[i:min(i+chunk, len(text))]))
			}
			s.Close()
			if out.String() != want {
				t.Fatalf("form %q chunk %d: %q", form, chunk, out.String())
			}
		}
	}
	var out strings.Builder
	s := newScrubber(&out, forms)
	s.Write([]byte("a partial " + theSecret[:10]))
	s.Close()
	if !strings.Contains(out.String(), theSecret[:10]) {
		t.Fatalf("a partial match was lost: %q", out.String())
	}
}

func TestTheScrubberNeverRebuildsASecretFromTheTextAroundAMask(t *testing.T) {
	t.Parallel()
	forms := node.SecretForms([]byte("cret"))
	text := "crcretet"
	var one strings.Builder
	s := newScrubber(&one, forms)
	s.Write([]byte(text))
	s.Close()
	if strings.Contains(one.String(), "cret") || !strings.Contains(one.String(), "[masked]") {
		t.Fatalf("one write: %q", one.String())
	}
	for chunk := 1; chunk < len(text); chunk++ {
		var out strings.Builder
		s := newScrubber(&out, forms)
		for i := 0; i < len(text); i += chunk {
			s.Write([]byte(text[i:min(i+chunk, len(text))]))
		}
		s.Close()
		if strings.Contains(out.String(), "cret") {
			t.Fatalf("chunk %d: %q", chunk, out.String())
		}
	}
}

func TestTheMarkerIsTheFirstCandidateWithAByteNoFormHolds(t *testing.T) {
	t.Parallel()
	for secret, want := range map[string]string{
		theSecret:                  secretMask,
		"[secret]":                 "[masked]",
		"[secret][masked]<secret>": "\x00",
	} {
		if got := chooseMask(node.SecretForms([]byte(secret))); got != want {
			t.Errorf("secret %q: marker %q, want %q", secret, got, want)
		}
	}
}

func TestTheScrubberWritesAPromptWithoutANewlineAtOnce(t *testing.T) {
	t.Parallel()
	forms := node.SecretForms([]byte(theSecret))
	var out strings.Builder
	s := newScrubber(&out, forms)
	s.Write([]byte("Password: "))
	if out.String() != "Password: " {
		t.Fatalf("the prompt was held back: %q", out.String())
	}
	s.Write([]byte(theSecret[:5]))
	if out.String() != "Password: " {
		t.Fatalf("a possible start of the secret was written: %q", out.String())
	}
	s.Write([]byte(theSecret[5:] + "\n"))
	s.Close()
	if out.String() != "Password: [secret]\n" {
		t.Fatalf("a secret split across two writes: %q", out.String())
	}
}

func TestCancellingTheCommandEndsTheChildOfSecretExec(t *testing.T) {
	t.Setenv(secretChildMode, "sleep")
	t.Setenv(secretChildVar, "TOKEN")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- (&cmd{ctx: ctx}).runScrubbed([]string{os.Args[0]}, "TOKEN", []byte(theSecret))
	}()
	time.Sleep(300 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a cancelled child reported success")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the child outlived the cancelled command")
	}
}

func TestSecretSendRefusesATextHoldingTheSecretInAnyForm(t *testing.T) {
	d, p := secretDaemon(t)
	for _, form := range node.SecretForms([]byte(theSecret)) {
		_, err := sendSecret(t, d, p, theSecret, "--text", "here it is: "+string(form))
		if err == nil || strings.Contains(err.Error(), string(form)) {
			t.Fatalf("text with %q: %v", form, err)
		}
	}
	if l, _, _ := d.run(t, false, "", "secret", "list"); !strings.Contains(l, "No secrets") {
		t.Fatalf("a refused send left an entry: %s", l)
	}
	if _, err := sendSecret(t, d, p, theSecret, "--text", "the deploy key"); err != nil {
		t.Fatalf("an ordinary text: %v", err)
	}
}

func TestSecretSendFromAFileWithATrailingNewlineIsMaskedWhenTheChildPrintsItTrimmed(t *testing.T) {
	for _, tail := range []string{"\n", "\r\n"} {
		d, p := secretDaemon(t)
		out, err := sendSecret(t, d, p, theSecret+tail)
		if err != nil {
			t.Fatal(err)
		}
		msg, _ := idsOf(t, out)
		so, _, err := execSecret(t, d, msg, "trimmed")
		if err != nil || so != "token=[secret]|\n" {
			t.Fatalf("tail %q: %q %v", tail, so, err)
		}
	}
	d, p := secretDaemon(t)
	if _, err := sendSecret(t, d, p, "\n"); !errors.Is(err, errUsage) {
		t.Fatalf("a lone newline is an empty secret: %v", err)
	}
}

func TestSecretSendKeepsEveryByteButOneFinalLineEndingAndChecksTheTextAgainstTheInput(t *testing.T) {
	d, p := secretDaemon(t)
	in := "  \n lead" + theSecret + " \r\n\n"
	out, err := sendSecret(t, d, p, in)
	if err != nil {
		t.Fatal(err)
	}
	msg, _ := idsOf(t, out)
	so, _, err := execSecret(t, d, msg, "echo")
	if err != nil || so != "token=[secret]\n" {
		t.Fatalf("masked echo: %q %v", so, err)
	}
	if so, _, err = execSecret(t, d, msg, "len"); err != nil || so != strconv.Itoa(len(in)-1)+"\n" {
		t.Fatalf("stored length: %q %v, want %d", so, err, len(in)-1)
	}
	raw := "tok3n-value"
	enc := base64.StdEncoding.EncodeToString([]byte(raw + "\n"))
	if _, err := sendSecret(t, d, p, raw+"\n", "--text", "see "+enc); !errors.Is(err, errUsage) {
		t.Fatalf("a text holding the base64 of the untrimmed input: %v", err)
	}
}
