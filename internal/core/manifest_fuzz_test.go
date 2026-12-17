package core

import "testing"

func FuzzParseManifestAndKey(f *testing.F) {
	f.Add([]byte(`{"v":1,"salt":"0123456789abcdef0123456789abcdef","files":[{"name":"a.txt","size":1,"sha384":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}]}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(`not json`))
	f.Add([]byte{0x01, 0x02, 0x03})
	f.Fuzz(func(t *testing.T, data []byte) {
		if m, err := ParseManifest(data); err == nil {
			if _, err := EncodeManifest(m); err != nil {
				t.Fatalf("parsed manifest failed to re-encode: %v", err)
			}
		}
		_, _ = ParsePublicKey(data)
		s := string(data)
		_ = ValidFileName(s)
		_ = ValidFileType(s)
		_, _ = ParseOffset(s)
	})
}
