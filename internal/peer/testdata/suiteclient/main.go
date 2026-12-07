// Command suiteclient is a TLS 1.3 client built apart from a2p2, so that
// it does not carry internal/peer's cipher-suite override: the test
// TestTheServerChoosesAES256ForAnIndependentClient runs it against a real
// a2p2 server. Usage: suiteclient ADDR default|no-aes256. It prints the
// suite and group negotiated, or "error: ..." and exits 1.
package main

import (
	"crypto/tls"
	"fmt"
	"net"
	"os"
	"time"
	_ "unsafe" // go:linkname
)

//go:linkname defaultCipherSuitesTLS13 crypto/tls.defaultCipherSuitesTLS13
var defaultCipherSuitesTLS13 []uint16

//go:linkname defaultCipherSuitesTLS13NoAES crypto/tls.defaultCipherSuitesTLS13NoAES
var defaultCipherSuitesTLS13NoAES []uint16

func main() {
	addr, mode := os.Args[1], os.Args[2]
	switch mode {
	case "default": // Go's own offer: AES-128-GCM first where the hardware has AES
	case "no-aes256":
		s := []uint16{tls.TLS_AES_128_GCM_SHA256, tls.TLS_CHACHA20_POLY1305_SHA256}
		defaultCipherSuitesTLS13, defaultCipherSuitesTLS13NoAES = s, s
	default:
		fmt.Println("error: unknown mode")
		os.Exit(2)
	}
	fmt.Fprintf(os.Stderr, "offering %v\n", defaultCipherSuitesTLS13)
	raw, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(5 * time.Second))
	c := tls.Client(raw, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS13})
	// The client's side of a TLS 1.3 handshake ends once it has sent its
	// Finished, before the server checks the (absent) client certificate,
	// so the suite the server chose is known here either way.
	if err := c.Handshake(); err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
	cs := c.ConnectionState()
	fmt.Println(tls.CipherSuiteName(cs.CipherSuite), cs.CurveID)
}
