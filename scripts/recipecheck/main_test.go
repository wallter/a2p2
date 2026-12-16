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
  a2p2 room list [ROOM]
  a2p2 net check --invite
  a2p2 status --agent LABEL
  a2p2 mcp --harness NAME
  a2p2 stop | daemon | version
`))
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{
		`send {"text":"a2p2 -- $BIN mcp --bad"}`,
		`a2p2 send "run a2p2 -- $BIN mcp --bad"`,
		"sudo", "a2p2 v0.7.0", "codex mcp add a2p2 -- $BIN mcp --harness codex",
		"codex mcp add a2p2 -- ~/.local/bin/a2p2 mcp --harness codex",
		"agy mcp add a2p2 -- a2p2 mcp --harness agy",
		"~/.local/bin/a2p2 version", "a2p2 status --agent reviewer",
	} {
		if err := g.checkGuide(code); err != nil {
			t.Errorf("guide %q: %v", code, err)
		}
	}
	for _, code := range []string{
		"a2p2 status --agen reviewer", "a2p2 v0.7.0 && a2p2 typo",
		"codex mcp add a2p2 -- $BIN mcp --harnes codex", "$BIN mcp --typo", "~/.local/bin/a2p2 typo",
		`inbox {"wate":30}`, `inbx {}`,
	} {
		if err := g.checkGuide(code); err == nil {
			t.Errorf("accepted guide typo %q", code)
		}
	}
	for _, code := range []string{
		"send_uncertain", "not_registered", "daemon_features", "listening",
		"all", "addressed", "none", "text_cut",
		"here", "partial", "coming", "fetching", "gone", "files_pending", "path", "state",
		`send {"text":"a2p2 made-up --flag", "to": ["label@machine"]}`,
		`send {"text":"hi"}`, `send {"replaces":"123456789abc","text":""}`,
		`inbox {"recent":5,"skipped":true,"before":"<first id>"}`,
		`inbox {"fetch":"<file SHA-384>","seen":"<page token>"}`,
		`inbox {"fetch":"<sha384>","wait_seconds":10}`,
		`inbox {"seen":"<page token>","max_bytes":1024}`,
		`inbox {"thread":"<root id>","after":"<last id>"}`,
		`inbox {"wait_seconds": 30, "peek": false}`, `inbox {}`, `seen`,
		"a2p2 wait --room local --notify --as mine", "a2p2 net check --invite", "a2p2 version",
		`a2p2 send "pass --foo; a2p2 bogus"`, "config {", "a2p2 help all", "a2p2 send --help",
		"a2p2 version --help", "a2p2 net --help", "a2p2 room --help", "a2p2 net check --help",
	} {
		if err := g.check(code); err != nil {
			t.Errorf("%s: %v", code, err)
		}
	}
	for code, want := range map[string]string{
		"addresed":                         "unknown word",
		"text_cutt":                        "unknown word",
		"send_uncertian":                   "unknown word",
		"fetchign":                         "unknown word",
		"listenting":                       "unknown word",
		"daemon_featuers":                  "unknown word",
		`send {"room":"local", "typo":42}`: "unknown argument",
		`$ ack {}`:                         "missing",
		`ack {}`:                           "missing",

		`inbox {"room":"local","thread":"<id>"}`:                "thread ID selects",
		`inbox {"peek":true,"limit":1}`:                         "omit limit",
		`inbox {"level":"adressd"}`:                             "level is",
		`inbox {"fetch":"<sha384>","max_bytes":1024}`:           "omit max_bytes",
		`inbox {"max_bytes":128}`:                               "at least",
		`inbox {"seen":"<token>","peek":true,"max_bytes":1024}`: "separate call",

		`inbox {"recent":"many"}`:                         "wrong type",
		`inbox {"recent":1.5}`:                            "wrong type",
		`inbox {"recent":null}`:                           "wrong type",
		`send {"text":"hi","to":[1]}`:                     "wrong type",
		`send {"text":"hi","files":null}`:                 "file path",
		`send {"text":"hi","files":[]}`:                   "file path",
		`send {"text":"hi","to":null}`:                    "recipient",
		`reply {"id":"123456789abc","text":"hi","to":[]}`: "recipient",
		`send {"text":"hi","to":[" "]}`:                   "blank",
		`send {"text":"hi","reply_to":""}`:                "blank",
		`ask_human {"room":"","question":"done?"}`:        "blank",
		`send {"text":"hi","replaces":""}`:                "blank",
		`inbox {"room":"","level":"none"}`:                "blank",
		`ack {"id":"a","id":"b"}`:                         "duplicate",
		`inbox {"recent":}`:                               "invalid",
		`inbox {"peek":true} {}`:                          "invalid",
		`send_now {}`:                                     "unknown tool",
		"a2p2 net --help --typo":                          "no flag",
		"a2p2 help --help":                                "no flag",
		"a2p2 send --help --hlep":                         "no flag",
		"a2p2 wait --roo":                                 "no flag",
		"a2p2 wait --peek":                                "no flag",
		"a2p2 net on --invite":                            "no flag",
		"a2p2 version && a2p2 net typo":                   "unknown command",
	} {
		if err := g.check(code); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", code, want, err)
		}
	}
}
