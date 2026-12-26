package harness

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// randomSettings writes a settings file as a person might: comments anywhere a
// space may stand, trailing commas, and any line breaks.
type randomSettings struct {
	*rand.Rand
	b     strings.Builder
	notes int
}

func (r *randomSettings) gap() {
	for range r.IntN(3) {
		switch r.IntN(6) {
		case 0:
			r.notes++
			fmt.Fprintf(&r.b, "// note %d, \"x\": {} \n", r.notes)
		case 1:
			r.notes++
			fmt.Fprintf(&r.b, "/* note %d } ] , */", r.notes)
		default:
			r.b.WriteString([]string{" ", "\n", "\n  ", "\t"}[r.IntN(4)])
		}
	}
}

func (r *randomSettings) value(depth int, path string) {
	kind := r.IntN(5)
	if depth > 3 {
		kind = r.IntN(3)
	}
	switch kind {
	case 0:
		r.b.WriteString(`"a // no comment, \" } /* neither */"`)
	case 1:
		r.b.WriteString([]string{"1.50", "true", "null", "-3e2"}[r.IntN(4)])
	case 2:
		r.b.WriteString(`""`)
	case 3:
		r.list('[', ']', r.IntN(4), func(int) { r.value(depth+1, path+"[") })
	case 4:
		r.object(depth+1, path, nil)
	}
}

func (r *randomSettings) list(open, end byte, n int, item func(i int)) {
	r.b.WriteByte(open)
	for i := range n {
		r.gap()
		item(i)
		r.gap()
		if i < n-1 || r.IntN(3) == 0 {
			r.b.WriteByte(',')
		}
	}
	r.gap()
	r.b.WriteByte(end)
}

func (r *randomSettings) object(depth int, path string, must []string) {
	keys := append([]string{}, must...)
	for i := range r.IntN(4) {
		keys = append(keys, fmt.Sprintf("k%d", i))
	}
	r.Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })
	r.list('{', '}', len(keys), func(i int) {
		fmt.Fprintf(&r.b, "%q", keys[i])
		r.gap()
		r.b.WriteByte(':')
		r.gap()
		switch k := keys[i]; {
		case k == "mcp" && r.IntN(2) == 0:
			r.object(depth+1, "mcp", []string{"servers"})
		case k == "mcp" || k == "servers":
			r.object(depth+1, k, nil)
		default:
			r.value(depth+1, path+"."+k)
		}
	})
}

func TestEditingAnySettingsFileKeepsItsCommentsAndUninstallRestoresItsValues(t *testing.T) {
	o := Options{Binary: "/opt/a2p2", StateDir: t.TempDir(), HomeDir: t.TempDir()}
	edited := 0
	for seed := range uint64(1500) {
		r := &randomSettings{Rand: rand.New(rand.NewPCG(seed, 7))}
		r.gap()
		var must []string
		if r.IntN(2) == 0 {
			must = []string{"mcp"}
		}
		r.object(0, "", must)
		r.gap()
		orig := []byte(r.b.String())
		if _, err := jsonDoc(orig); err != nil {
			t.Fatalf("seed %d: the test wrote no settings file: %v\n%s", seed, err, orig)
		}
		added, err := opencodeServers.added(orig, o)
		if err != nil {
			continue // refused, and so left as it is
		}
		edited++
		if found, cmd, err := opencodeServers.find(added, o); !found || cmd != o.Binary || err != nil {
			t.Fatalf("seed %d: entry %v %q %v in\n%s\nfrom\n%s", seed, found, cmd, err, added, orig)
		}
		if !sameComments(orig, added) {
			t.Fatalf("seed %d: a comment is lost:\n%s\nfrom\n%s", seed, added, orig)
		}
		back, had, err := opencodeServers.del(added)
		if err != nil || !had {
			t.Fatalf("seed %d: remove: %v %v\n%s", seed, had, err, added)
		}
		if !sameComments(orig, back) {
			t.Fatalf("seed %d: removing lost a comment:\n%s\nfrom\n%s", seed, back, orig)
		}
		// An empty "mcp" or "servers" may go with the entry; nothing else may.
		if x, y := withoutEmptyServers(t, orig), withoutEmptyServers(t, back); !bytes.Equal(x, y) {
			t.Fatalf("seed %d: values changed:\n%s\nfrom\n%s", seed, back, orig)
		}
	}
	if edited < 1200 {
		t.Fatalf("only %d of 1500 files were edited", edited)
	}
}

func withoutEmptyServers(t *testing.T, b []byte) []byte {
	t.Helper()
	doc, err := jsonDoc(b)
	if err != nil {
		t.Fatal(err)
	}
	if mcp, ok := doc["mcp"].(map[string]any); ok {
		if s, ok := mcp["servers"].(map[string]any); ok && len(s) == 0 {
			delete(mcp, "servers")
		}
		if len(mcp) == 0 {
			delete(doc, "mcp")
		}
	}
	return encodeJSON(doc)
}
