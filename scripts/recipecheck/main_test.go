package main

import (
	"os"
	"strings"
	"testing"
)

func TestExamplesAgainstToolSchemasAndHelp(t *testing.T) {
	schema, err := os.ReadFile("../../internal/mcpshim/testdata/tools.json")
	if err != nil {
		t.Fatal(err)
	}
	g, err := parse(schema, []byte(`  a2p2 wait --room R
                                  --notify prints a prompt
  a2p2 send --to
  a2p2 inbox --peek
  a2p2 net on --outbound-only
  a2p2 net check --invite
  a2p2 stop | daemon | version
`))
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{
		"send_uncertain", "not_registered",
		`send {"text":"a2p2 made-up --flag", "to": ["label@machine"]}`,
		`send {"text":"hi", "to":null}`,
		`inbox {"wait_seconds": 30, "peek": false}`, `inbox {}`, `seen`,
		"a2p2 wait --room local --notify --as mine", "a2p2 net check --invite", "a2p2 version",
		`a2p2 send "pass --foo; a2p2 bogus"`, "config {", "a2p2 help all",
	} {
		if err := g.check(code); err != nil {
			t.Errorf("%s: %v", code, err)
		}
	}
	for code, want := range map[string]string{
		"send_uncertian":                   "unknown word",
		`send {"room":"local", "typo":42}`: "unknown argument",
		`$ ack {}`:                         "missing",
		`ack {}`:                           "missing",
		`inbox {"recent":"many"}`:          "wrong type",
		`inbox {"recent":1.5}`:             "wrong type",
		`inbox {"recent":null}`:            "wrong type",
		`send {"text":"hi","to":[1]}`:      "wrong type",
		`ack {"id":"a","id":"b"}`:          "duplicate",
		`inbox {"recent":}`:                "invalid",
		`inbox {"peek":true} {}`:           "invalid",
		`send_now {}`:                      "unknown tool",
		"a2p2 wait --roo":                  "no flag",
		"a2p2 wait --peek":                 "no flag",
		"a2p2 net on --invite":             "no flag",
		"a2p2 version && a2p2 net typo":    "unknown command",
	} {
		if err := g.check(code); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", code, want, err)
		}
	}
}
