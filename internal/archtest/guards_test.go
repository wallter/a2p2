package archtest

import (
	"fmt"
	"go/ast"
	"strings"
	"testing"
)

// guardNames are the names the rules of this package match by text, so a
// rename would turn a rule off without a sound. "dir Recv.name" is a method or
// a field, "dir name" a function, constant or variable of that directory.
var guardNames = []string{
	// store-one-tx, store-lock-order
	"internal/store Store.db", "internal/store Store.tx", "internal/store Store.View", "internal/store Store.gated",
	"internal/store Store.fileMu", "internal/store Store.stageMu",
	// blob-sync-before-row
	"internal/store syncDir", "internal/store holdTx",
	// durable-store-open, store-no-unsafe-open
	"internal/store OpenTest", "internal/store oNoFollow", "internal/store openLeafNoFollow",
}

// guardPackages are the packages the layer rules name by path.
var guardPackages = []string{
	"cmd/a2p2", "internal/core", "internal/members", "internal/wire", "internal/prompts",
	"internal/store", "internal/addrbook", "internal/display", "internal/node", "internal/peer",
	"internal/localapi", "internal/mcpshim", "internal/web", "internal/daemon", "internal/harness",
	"internal/model/delivery",
}

// declared lists what the files declare, in the form of guardNames, and their
// directories.
func declared(files []parsedFile) map[string]bool {
	have := map[string]bool{}
	for _, pf := range files {
		dir := pf.rel[:strings.LastIndex(pf.rel, "/")]
		have[dir] = true
		add := func(recv string, names ...*ast.Ident) {
			for _, n := range names {
				have[dir+" "+recv+n.Name] = true
			}
		}
		for _, decl := range pf.file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				recv := ""
				if d.Recv != nil && len(d.Recv.List) == 1 {
					t := d.Recv.List[0].Type
					if star, ok := t.(*ast.StarExpr); ok {
						t = star.X
					}
					if id, ok := t.(*ast.Ident); ok {
						recv = id.Name + "."
					}
				}
				add(recv, d.Name)
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.ValueSpec:
						add("", s.Names...)
					case *ast.TypeSpec:
						if st, ok := s.Type.(*ast.StructType); ok {
							for _, f := range st.Fields.List {
								add(s.Name.Name+".", f.Names...)
							}
						}
					}
				}
			}
		}
	}
	return have
}

func checkGuardNames(files []parsedFile, names []string) []string {
	have := declared(files)
	var errs []string
	for _, n := range names {
		if !have[n] {
			errs = append(errs, fmt.Sprintf("[ARCH: stale-guard] %s is not found, so the rule that names it checks nothing. Fix: give the rule the new name (internal/archtest).", n))
		}
	}
	return errs
}

func TestGuardsNameWhatExists(t *testing.T) {
	files := walkProdGo(t, repoRoot(t), "cmd", "internal")
	for _, msg := range checkGuardNames(files, append(guardNames, guardPackages...)) {
		t.Error(msg)
	}
	neg := checkGuardNames([]parsedFile{
		parseSnippet(t, "internal/store/renamed.go", `package store
type Store struct{ database, fileMu int }
func (s *Store) tx() {}
func syncDirectory() {}`),
	}, []string{"internal/store Store.db", "internal/store Store.fileMu", "internal/store Store.tx",
		"internal/store syncDir", "internal/store", "internal/peer"})
	if len(neg) != 3 {
		t.Fatalf("negative guard-name check expected 3 violations, got %d: %v", len(neg), neg)
	}
}
