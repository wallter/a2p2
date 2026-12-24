package wire

import "testing"

func FuzzDecodeDialBackAndJoin(f *testing.F) {
	f.Add([]byte(`{"v":3,"addrs":["127.0.0.1:7423"]}`))
	f.Add([]byte(`{"v":3,"results":[{"addr":"127.0.0.1:7423","ok":true}]}`))
	f.Add([]byte(`{"v":3,"op":"preview","invite":"0123456789abcdef"}`))
	f.Add([]byte(`{}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = DecodeDialBackRequest(data)
		_, _ = DecodeDialBackResponse(data, []string{"127.0.0.1:7423"})
		_, _ = DecodeJoinRequest(data)
	})
}
