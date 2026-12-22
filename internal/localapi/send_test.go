package localapi

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func BenchmarkSendOptions(b *testing.B) {
	for _, tc := range []struct{ name, body string }{
		{"post", `{"agent":"alice","text":"hi"}`},
		{"reply", `{"agent":"alice","room":"local","to":["bob"],"reply_to":"123456789abc","client_ref":"test:1","text":"ok"}`},
		{"escaped", `{"agent":"alice","room":"lo\u0063al","to":["bob"],"reply_to":"123456789abc","client_ref":"test:\u0031","text":"ok"}`},
		{"files", `{"agent":"alice","room":"local","to":["bob","carol"],"text":"review","files":["/tmp/report","/tmp/b"]}`},
	} {
		b.Run(tc.name, func(b *testing.B) {
			raw := []byte(tc.body)
			b.ReportAllocs()
			for b.Loop() {
				var r incomingSend
				if err := json.Unmarshal(raw, &r); err != nil {
					b.Fatal(err)
				}
				if _, err := r.input(); err != nil {
					b.Fatal(err)
				}
				if _, err := r.Files.FilePaths(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestSendDecodingPreservesExplicitSelectors(t *testing.T) {
	t.Parallel()
	const body = `{"text":"hi","room":"café","reply_to":"ab\u0063","client_ref":" ","to":["bob","carol"],"files":["a\\b","c"]}`
	var r incomingSend
	if err := json.NewDecoder(strings.NewReader(body)).Decode(&r); err != nil {
		t.Fatal(err)
	}
	in, err := r.input()
	if err != nil {
		t.Fatal(err)
	}
	if in.Room != "café" || in.ReplyTo != "abc" || in.ClientRef != " " || !slices.Equal(in.To, []string{"bob", "carol"}) {
		t.Fatalf("decoded send = %+v", in)
	}
	files, err := r.Files.FilePaths()
	if err != nil || !slices.Equal(files, []string{`a\b`, "c"}) {
		t.Fatalf("files = %q, err = %v", files, err)
	}

	var invalid incomingSend
	if err := json.Unmarshal([]byte(`{"room":"local","room":{"name":["local"]},"text":"hi","reply_to":"abc","files":["ok",42]}`), &invalid); err != nil {
		t.Fatal(err)
	}
	if _, err := invalid.input(); err == nil || !strings.Contains(err.Error(), "room must be a nonblank string") {
		t.Fatalf("nested room error = %v", err)
	}

	if invalid.ReplyTo.value != "abc" {
		t.Fatal("lost selector after nested room")
	}
	if files, err := invalid.Files.FilePaths(); files != nil || err == nil || !strings.Contains(err.Error(), "files must be an array") {
		t.Fatalf("partial files = %q, err = %v", files, err)
	}

	var repeated incomingSend
	if err := json.Unmarshal([]byte(`{"text":"hi","replaces":"abc","replaces":null,"reply_version":"v\ud800"}`), &repeated); err != nil {
		t.Fatal(err)
	}
	if repeated.ReplyVersion.value != "v\uFFFD" {
		t.Fatalf("reply version = %q", repeated.ReplyVersion.value)
	}
	if _, err := repeated.input(); err == nil || !strings.Contains(err.Error(), "replaces must be a nonblank string") {
		t.Fatalf("null replacement error = %v", err)
	}
}
