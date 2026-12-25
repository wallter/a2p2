package harness

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/prompts"
)

func claudeHookLine(t *testing.T, o Options) Check {
	t.Helper()
	for _, c := range Doctor(o) {
		if c.Name == "claude hook" {
			return c
		}
	}
	t.Fatal("no claude hook line")
	return Check{}
}

func TestInstallAddsThePromptHookBesideForeignOnesAndUninstallTakesIt(t *testing.T) {
	t.Parallel()
	o, _ := setup(t)
	p := hookPath("claude", o)
	const theirs = `{"matcher":"Bash","hooks":[{"type":"command","command":"my-policy"}]}`
	writeHooks(t, p, `{"hooks":{"PermissionRequest":[`+theirs+`]}}`)
	entries := func() []json.RawMessage {
		var doc struct {
			Hooks map[string][]json.RawMessage `json:"hooks"`
		}
		if err := json.Unmarshal([]byte(readString(t, p)), &doc); err != nil {
			t.Fatal(err)
		}
		return doc.Hooks[PromptEvent]
	}
	if _, err := Install("claude", o); err != nil {
		t.Fatal(err)
	}
	if es := entries(); len(es) != 2 || !strings.Contains(string(es[0]), "my-policy") || !canAsk("claude", o) {
		t.Fatalf("installed: %s", es)
	}
	if c := claudeHookLine(t, o); !c.OK || !strings.Contains(c.Info, "answer permission prompts from elsewhere") {
		t.Fatalf("doctor: %+v", c)
	}

	cut := regexp.MustCompile(`(PermissionRequest",\s*"timeout": ?)604800`).ReplaceAllString(readString(t, p), "${1}5")
	writeHooks(t, p, cut)
	if c := claudeHookLine(t, o); c.OK || c.Fix != "a2p2 install claude" || !strings.Contains(c.Info, "missing") {
		t.Fatalf("doctor passes a hook that is cut after 5 s: %+v\n%s", c, readString(t, p))
	}
	if _, err := Install("claude", o); err != nil || !canAsk("claude", o) || len(entries()) != 2 {
		t.Fatalf("not repaired: %v %s", err, entries())
	}
	if _, err := Uninstall("claude", o); err != nil || canAsk("claude", o) || len(entries()) != 1 {
		t.Fatalf("uninstall: %v %s", err, entries())
	}
}

func TestThePromptHookNeverGivesMoreThanOneAnswer(t *testing.T) {
	for v, want := range map[prompts.Verdict]string{prompts.Once: "allow", prompts.Deny: "deny"} {
		var out struct {
			HookSpecificOutput struct {
				HookEventName string
				Decision      map[string]any
			}
		}
		if err := json.Unmarshal([]byte(PromptAnswer(v)), &out); err != nil {
			t.Fatal(err)
		}
		d := out.HookSpecificOutput.Decision
		if out.HookSpecificOutput.HookEventName != PromptEvent || d["behavior"] != want || d["updatedInput"] != nil || d["updatedPermissions"] != nil {
			t.Errorf("%s: %s", v, PromptAnswer(v))
		}
	}
	for _, v := range []prompts.Verdict{"", "always", "allow"} {
		if out := PromptAnswer(v); out != "" {
			t.Errorf("%q: %s", v, out)
		}
	}
}
