package harness

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
)

// These events stop before the daemon call, isolating hook input costs.
func BenchmarkHookInput(b *testing.B) {
	const wake = `{"cwd":"/work/proj","prompt":"` + WakePrompt + `"}`
	const item = `{"kind":"text","index":123,"value":"some harness metadata"}`
	for _, tc := range []struct{ name, event, body string }{
		{"wake", "UserPromptSubmit", wake},
		{"stop", "Stop", `{"cwd":"/work/proj","stop_hook_active":true}`},
		{"metadata", "UserPromptSubmit", `{"metadata":[` + strings.Repeat(item+",", 1023) + item + `],` + wake[1:]},
	} {
		b.Run(tc.name, func(b *testing.B) {
			if !json.Valid([]byte(tc.body)) {
				b.Fatal("invalid hook fixture")
			}
			c := new(localapi.Client)
			b.ReportAllocs()
			for b.Loop() {
				r := strings.NewReader(tc.body)
				if err := Hook(context.Background(), c, "codex", tc.event, r, io.Discard); err != nil {
					b.Fatal(err)
				}
				if r.Len() != 0 {
					b.Fatal("hook did not read the full fixture")
				}
			}
		})
	}
}
