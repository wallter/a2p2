// Command recipecheck checks one-line examples in guides, recipes and skills.
// It reads the MCP golden file and CLI help, never runs examples.
package main

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/mcpshim"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

type tool struct {
	Name        string `json:"name"`
	InputSchema struct {
		Required   []string            `json:"required"`
		Properties map[string]property `json:"properties"`
	} `json:"inputSchema"`
}

type property struct {
	Type  any       `json:"type"`
	Items *property `json:"items"`
}

// Only the types used by the tools. Fail closed on a new schema shape.
func (p property) accepts(v jsontext.Value) bool {
	switch typ := p.Type.(type) {
	case []any:
		for _, t := range typ {
			if (property{t, p.Items}).accepts(v) {
				return true
			}
		}
	case string:
		switch typ {
		case "null":
			return v.Kind() == 'n'
		case "string":
			return v.Kind() == '"'
		case "boolean":
			return v.Kind() == 't' || v.Kind() == 'f'
		case "integer":
			return v.Kind() == '0' && json.Unmarshal(v, new(int64)) == nil
		case "array":
			var items []jsontext.Value
			if p.Items == nil || v.Kind() != '[' || json.Unmarshal(v, &items) != nil {
				return false
			}
			for _, item := range items {
				if !p.Items.accepts(item) {
					return false
				}
			}
			return true
		}
	}
	return false
}

func (t tool) check(args string) error {
	var values map[string]jsontext.Value
	if err := json.Unmarshal([]byte(args), &values); err != nil {
		return err
	}
	for k, v := range values {
		p, ok := t.InputSchema.Properties[k]
		if !ok {
			return fmt.Errorf("unknown argument %q", k)
		}
		if !p.accepts(v) {
			return fmt.Errorf("wrong type for %q, expected %v", k, p.Type)
		}
	}
	for _, k := range t.InputSchema.Required {
		if _, ok := values[k]; !ok {
			return fmt.Errorf("missing %q", k)
		}
	}
	return mcpshim.CheckSelectors(t.Name, []byte(args))
}

type guide struct {
	tools    map[string]tool
	words    map[string]bool
	commands map[string][]string
}

const allowed = "local everyone human id parent from created kind local_agents more agents_seen_writing claude codex agy opencode hermes pi yes ok recent answer_from from_this_machine person handled_report daemon_features listening files_pending path state text_cut"

func command(fields []string) string {
	if len(fields) > 1 && (fields[0] == "net" || fields[0] == "room") {
		return strings.Join(fields[:2], " ")
	}
	return fields[0]
}

func parse(schema, help []byte) (guide, error) {
	g := guide{map[string]tool{}, map[string]bool{}, map[string][]string{"help": nil}}
	var tools []tool
	if err := json.Unmarshal(schema, &tools); err != nil {
		return g, err
	}
	if len(tools) < 7 {
		return g, fmt.Errorf("incomplete tools file")
	}
	for _, t := range tools {
		g.tools[t.Name] = t
		g.words[t.Name] = true
		for k := range t.InputSchema.Properties {
			g.words[k] = true
		}
	}
	for _, code := range node.ErrorCodes {
		g.words[code] = true
	}
	for _, state := range []string{node.FetchHere, node.FetchPartial, node.FetchComing, node.FetchFetching,
		node.FetchUnavailable, node.FetchGone, node.FetchTooLarge} {
		g.words[state] = true
	}
	for _, w := range strings.Fields(allowed) {
		g.words[w] = true
	}
	indent := strings.Repeat(" ", 34)
	var keys []string
	for line := range strings.SplitSeq(string(help), "\n") {
		if rest, ok := strings.CutPrefix(line, "  a2p2 "); ok {
			fields := strings.Fields(rest)
			if len(fields) == 0 {
				return g, fmt.Errorf("empty command in help")
			}
			cmd := command(fields)
			keys = []string{cmd}
			if cmd != fields[0] {
				// net and room list only subcommands, but each parent has help.
				g.commands[fields[0]+" --help"] = nil
			}
			g.words[fields[0]] = true
			// Grouped commands such as stop | daemon | version.
			for i := 1; i+1 < len(fields) && fields[i] == "|"; i += 2 {
				g.words[fields[i+1]] = true
				keys = append(keys, fields[i+1])
			}
		} else if !strings.HasPrefix(line, indent) {
			keys = nil
		}
		for _, key := range keys {
			g.commands[key] = append(g.commands[key], flag.FindAllString(line, -1)...)
		}
		if strings.Contains(line, "a2p2 uninstall NAME") {
			g.commands["uninstall"] = nil
			g.words["uninstall"] = true
		}
	}
	return g, nil
}

var (
	bare   = regexp.MustCompile("^[a-z_]+$")
	call   = regexp.MustCompile(`^(?:\$\s+)?([A-Za-z0-9_-]+)\s*(\{.*)$`)
	flag   = regexp.MustCompile(`--[a-zA-Z0-9_-]+`)
	quoted = regexp.MustCompile(`"([^"\\]|\\.)*"|'[^']*'`)
	span   = regexp.MustCompile("`([^`]+)`")
)

// User guides include output, shell tools and third-party vocabulary.
// Keep the bare-word spelling check for recipes and skills only.
var guides = []string{"README.md", "llms.txt", "docs/INSTALL.md", "docs/HARNESSES.md"}
var versionOutput = regexp.MustCompile(`^a2p2 v[0-9]+\.[0-9]+\.[0-9]+$`)

func (g guide) checkGuide(code string) error {
	if bare.MatchString(code) || versionOutput.MatchString(code) {
		return nil
	}
	return g.check(code)
}

func cliBinary(word string) bool {
	return word == "a2p2" || word == "$BIN" || word == "~/.local/bin/a2p2"
}

func (g guide) check(code string) error {
	if m := call.FindStringSubmatch(code); m != nil {
		t, ok := g.tools[m[1]]
		if !ok {
			if m[2] == "{" {
				return nil
			} // e.g. a configuration block
			return fmt.Errorf("unknown tool %q", m[1])
		}
		if err := t.check(m[2]); err != nil {
			return fmt.Errorf("%s: %w", m[1], err)
		}
		return nil
	}
	if bare.MatchString(code) && !g.words[code] && !store.ValidLevel(code) {
		return fmt.Errorf("unknown word %q", code)
	}
	// CLI examples use simple commands. Do not interpret quoted message
	// bodies as more commands or flags.
	code = quoted.ReplaceAllString(code, "ARG")
	for _, part := range strings.FieldsFunc(code, func(r rune) bool { return strings.ContainsRune(";&|", r) }) {
		f := strings.Fields(part)
		for i, w := range f {
			// Harness registration names the server before --. Check
			// the actual invocation after it, never quoted message text.
			if w == "a2p2" && i > 0 && i+2 < len(f) && f[i+1] == "--" && cliBinary(f[i+2]) {
				continue
			}
			if !cliBinary(w) || i+1 == len(f) {
				continue
			}
			cmd := command(f[i+1:])
			h, ok := g.commands[cmd]
			if !ok {
				return fmt.Errorf("unknown command a2p2 %s", cmd)
			}
			for _, opt := range flag.FindAllString(strings.Join(f[i+1:], " "), -1) {
				// FlagSet handles --help for every command except help itself.
				if (cmd != "help" && opt == "--help") || opt == "--json" || opt == "--as" {
					continue
				}
				if !slices.Contains(h, opt) {
					return fmt.Errorf("a2p2 %s has no flag %s", cmd, opt)
				}
			}
			break
		}
	}
	return nil
}

func read(path string) []byte {
	b, err := os.ReadFile(path)
	if err != nil {
		fail(err)
	}
	return b
}

func fail(err error) { fmt.Fprintln(os.Stderr, "recipes:", err); os.Exit(1) }

func main() {
	if len(os.Args) < 2 {
		fail(fmt.Errorf("expected help file and optional markdown paths"))
	}
	g, err := parse(read("internal/mcpshim/testdata/tools.json"), read(os.Args[1]))
	if err != nil {
		fail(err)
	}
	files := os.Args[2:]
	if len(files) == 0 {
		files = append(files, guides...)
		for _, name := range []string{"AGENTS.md", "recipes/README.md", "skills/a2p2/SKILL.md"} {
			if len(strings.TrimSpace(string(read(name)))) == 0 {
				fail(fmt.Errorf("%s is empty", name))
			}
		}
		for _, root := range []string{"recipes", "skills"} {
			err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
				if err == nil && !d.IsDir() && filepath.Ext(path) == ".md" {
					files = append(files, path)
				}
				return err
			})
			if err != nil {
				fail(err)
			}
		}
	}
	if len(files) == 0 {
		fail(fmt.Errorf("no files to check"))
	}
	failed := false
	for _, path := range files {
		lines := strings.Split(strings.TrimSuffix(string(read(path)), "\n"), "\n")
		limit := 0
		if filepath.Base(path) == "SKILL.md" {
			limit = 120
		} else if strings.HasPrefix(filepath.ToSlash(filepath.Clean(path)), "recipes/") {
			limit = 60
		}
		if limit > 0 && len(lines) >= limit {
			fmt.Fprintf(os.Stderr, "%s: %d lines, keep under %d\n", path, len(lines), limit)
			failed = true
		}
		validate := g.check
		if slices.Contains(guides, filepath.ToSlash(filepath.Clean(path))) {
			validate = g.checkGuide
		}
		fenced := false
		for i, line := range lines {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "```") {
				fenced = !fenced
				continue
			}
			check := func(code string) {
				if err := validate(strings.TrimSpace(code)); err != nil {
					fmt.Fprintf(os.Stderr, "%s:%d: %v\n", path, i+1, err)
					failed = true
				}
			}
			if fenced {
				check(line)
			} else {
				for _, m := range span.FindAllStringSubmatch(line, -1) {
					check(m[1])
				}
			}
		}
		if fenced {
			fmt.Fprintf(os.Stderr, "%s: unclosed code fence\n", path)
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
	fmt.Printf("recipes: %d files checked against MCP tools and CLI help\n", len(files))
}
