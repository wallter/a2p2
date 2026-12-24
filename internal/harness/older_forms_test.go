package harness

import (
	"strings"
	"testing"
)

// The hooks that v0.18.0, v0.19.0 and v0.20 wrote, with A2P2 for the binary.
const (
	oldPrompt = `{"hooks":[{"command":"A2P2 hook --harness NAME --event UserPromptSubmit","timeout":5,"type":"command"}]}`
	oldRewake = `{"hooks":[{"asyncRewake":true,"command":"exec A2P2 hook --harness claude --event Wake","timeout":604800,"type":"command"}]}`
	oldAsync  = `{"hooks":[{"async":true,"command":"exec A2P2 hook --harness codex --event Wake","timeout":604800,"type":"command"}]}`
	oldAgy    = `{"a2p2":{"PreInvocation":[{"command":"A2P2 hook --harness agy --event PreInvocation","timeout":5,"type":"command"}]}}`
)

func TestHooksOfEarlierReleasesAreReplacedAndRemoved(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ release, harness, file string }{
		{"v0.18 and v0.19", "claude", `{"hooks":{"UserPromptSubmit":[P],"Stop":[W]}}`},
		{"v0.18 and v0.19", "codex", `{"hooks":{"UserPromptSubmit":[P]}}`},
		{"v0.18 to v0.20", "agy", oldAgy},
		{"v0.20", "claude", `{"hooks":{"UserPromptSubmit":[P],"Stop":[W],"SessionStart":[W],"StopFailure":[W]}}`},
		{"v0.20", "codex", `{"hooks":{"UserPromptSubmit":[P],"Stop":[C]}}`},
	} {
		text := func(binary string) string {
			s := strings.NewReplacer("[P]", "["+oldPrompt+"]", "[W]", "["+oldRewake+"]", "[C]", "["+oldAsync+"]").Replace(c.file)
			return strings.NewReplacer("A2P2", binary, "NAME", c.harness).Replace(s)
		}
		o, _ := setup(t)
		o.Run = fakeCLI(o.HomeDir)
		p := hookPath(c.harness, o)
		writeHooks(t, p, text("/old/a2p2"))
		if _, err := Install(c.harness, o); err != nil {
			t.Fatal(c.release, c.harness, err)
		}
		got := readString(t, p)
		if strings.Contains(got, "/old/a2p2") || strings.Count(got, o.Binary+" hook") != len(hookEvents(specs[c.harness])) {
			t.Errorf("%s %s: install left\n%s", c.release, c.harness, got)
		}
		writeHooks(t, p, text(o.Binary))
		if _, err := Uninstall(c.harness, o); err != nil {
			t.Fatal(c.release, c.harness, err)
		}
		if got := readString(t, p); strings.Contains(got, "a2p2 hook") {
			t.Errorf("%s %s: uninstall left\n%s", c.release, c.harness, got)
		}
	}
}
