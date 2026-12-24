package wire

import "context"

const (
	ProbeReached     = "reached"
	ProbeRefused     = "refused"
	ProbeTimeout     = "timed_out"
	ProbeWrongKey    = "wrong_key"
	ProbeNotA2P2     = "not_a2p2"
	ProbeIntercepted = "intercepted"
	ProbeUnreachable = "unreachable"
	ProbeNotTried    = "not_tried"
)

// MaxIssuerRunes is the most of a certificate's claimed issuer that is kept and shown.
const MaxIssuerRunes = 64

type AddrCheck struct {
	Addr   string `json:"addr"`
	Result string `json:"result"`
	MS     int64  `json:"ms"`

	Node   string `json:"node,omitempty"`
	Detail string `json:"detail,omitempty"`

	Issuer string `json:"issuer,omitempty"`

	OnLink bool `json:"on_link,omitempty"`
}

type Prober interface {
	Probe(ctx context.Context, node, addr string) AddrCheck
}

func InterceptedDetail(issuer string) string {
	if issuer == "" {
		return "the certificate there is not the other machine's own"
	}
	return "the certificate there claims the issuer \"" + issuer + "\"; it is not the other machine's own"
}
