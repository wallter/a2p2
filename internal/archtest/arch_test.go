package archtest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func goBinary() string {
	if g := os.Getenv("GO"); g != "" {
		return g
	}
	return "go"
}

const modulePath = "github.com/wallter/a2p2"

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not locate go.mod from " + dir)
		}
		dir = parent
	}
}

type parsedFile struct {
	rel  string
	src  []byte
	fset *token.FileSet
	file *ast.File
}

func walkProdGo(t *testing.T, root string, dirs ...string) []parsedFile {
	t.Helper()
	return walkGo(t, root, []string{"testdata", ".git", "bridges"}, dirs...)
}

// walkGo parses every non-test Go file under dirs, leaving out directories named in skip.
func walkGo(t *testing.T, root string, skip []string, dirs ...string) []parsedFile {
	t.Helper()
	var out []parsedFile
	for _, sub := range dirs {
		base := filepath.Join(root, sub)
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				name := d.Name()
				if slices.Contains(skip, name) {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, rel, src, parser.ParseComments)
			if err != nil {
				return err
			}
			out = append(out, parsedFile{rel: rel, src: src, fset: fset, file: f})
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", sub, err)
		}
	}
	return out
}

func parseSnippet(t *testing.T, rel, src string) parsedFile {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, rel, []byte(src), parser.ParseComments)
	if err != nil {
		t.Fatalf("parse snippet %s: %v", rel, err)
	}
	return parsedFile{rel: rel, src: []byte(src), fset: fset, file: f}
}

type listPkg struct {
	ImportPath string   `json:"ImportPath"`
	Imports    []string `json:"Imports"`
	Deps       []string `json:"Deps"`
}

// mayImport is what the lower layers may import of this module: core <- wire <- store, addrbook, grants <- node, peer.
var mayImport = map[string][]string{
	"internal/members":  {"core"},
	"internal/wire":     {"core"},
	"internal/prompts":  {},
	"internal/store":    {"core", "wire"},
	"internal/addrbook": {"core", "store", "wire"},
	"internal/grants":   {"core", "display", "remote", "store"},
	"internal/mailwait": {"daemon", "localapi", "node"},
}

func checkImportDAG(pkgs []listPkg) []string {
	var errs []string
	for _, p := range pkgs {
		if !strings.HasPrefix(p.ImportPath, modulePath+"/") {
			continue
		}
		rel := strings.TrimPrefix(p.ImportPath, modulePath+"/")
		if strings.HasPrefix(rel, "internal/surfacetest") || strings.HasPrefix(rel, "internal/archtest") {
			continue
		}
		for _, imp := range p.Imports {
			if rel == "internal/display" {
				if strings.HasPrefix(imp, modulePath+"/") {
					errs = append(errs, fmt.Sprintf(
						"[ARCH: layer-dag] %s imports %s. Why: internal/display is a pure stdlib leaf package with zero internal dependencies. Fix: keep display escaping independent of internal packages.",
						rel, imp))
				}
				switch imp {
				case "os", "net", "net/http", "database/sql", "os/exec":
					errs = append(errs, fmt.Sprintf(
						"[ARCH: display-pure] %s imports %q. Why: internal/display is pure text escaping with no I/O. Fix: remove I/O imports from internal/display.",
						rel, imp))
				}
			}
			if rel == "internal/core" {
				if strings.HasPrefix(imp, modulePath+"/") {
					errs = append(errs, fmt.Sprintf(
						"[ARCH: layer-dag] %s imports %s. Why: internal/core is the pure leaf package with zero internal dependencies. Fix: keep shared primitives in internal/core or move the caller up a layer.",
						rel, imp))
				}
				switch imp {
				case "os", "net/http", "database/sql", "os/exec":
					errs = append(errs, fmt.Sprintf(
						"[ARCH: core-pure] %s imports %q. Why: internal/core performs no I/O (AGENTS.md). Fix: pass bytes or io.Reader into internal/core and perform I/O in internal/store, internal/peer, or internal/daemon.",
						rel, imp))
				}
			}
			if may, ok := mayImport[rel]; ok && strings.HasPrefix(imp, modulePath+"/") && !slices.Contains(may, strings.TrimPrefix(imp, modulePath+"/internal/")) {
				errs = append(errs, fmt.Sprintf(
					"[ARCH: layer-dag] %s imports %s. Why: of this module it may only import internal/{%s} (the package's doc comment). Fix: invert the dependency, or move the shared type down a layer.",
					rel, imp, strings.Join(may, ",")))
			}
			if rel == "internal/peer" && imp == modulePath+"/internal/node" {
				errs = append(errs, fmt.Sprintf(
					"[ARCH: peer-behaviour] %s imports %s. Why: the transport carries messages and knows nothing of what is done with them. Fix: use internal/wire or internal/addrbook, or add a method to a handler interface.",
					rel, imp))
			}
			if rel == "internal/node" {
				switch {
				case imp == "net/http", imp == "crypto/tls",
					strings.HasPrefix(imp, "github.com/modelcontextprotocol/"),
					imp == modulePath+"/internal/peer",
					imp == modulePath+"/internal/localapi",
					imp == modulePath+"/internal/mcpshim",
					imp == modulePath+"/internal/web",
					imp == modulePath+"/internal/daemon",
					imp == modulePath+"/internal/harness":
					errs = append(errs, fmt.Sprintf(
						"[ARCH: node-transport-isolation] %s imports %s. Why: internal/node must know nothing about HTTP, TLS, MCP, or outer layers (AGENTS.md). Fix: communicate through PullTransport/JoinTransport or domain status constants.",
						rel, imp))
				}
			}
			if !strings.HasPrefix(rel, "internal/model/") && imp == modulePath+"/internal/model/delivery" {
				errs = append(errs, fmt.Sprintf(
					"[ARCH: model-test-only] %s imports internal/model/delivery. Why: the executable delivery model is for test comparison only and must never be linked into the daemon (AGENTS.md). Fix: remove the import from production code.",
					rel))
			}
		}
	}
	return errs
}

func TestPackageImportDAG(t *testing.T) {
	root := repoRoot(t)
	cmd := exec.Command(goBinary(), "list", "-deps", "-json", "./cmd/...", "./internal/...")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list -deps -json: %v", err)
	}
	var pkgs []listPkg
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p listPkg
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("decode go list json: %v", err)
		}
		pkgs = append(pkgs, p)
	}
	for _, msg := range checkImportDAG(pkgs) {
		t.Error(msg)
	}

	neg := checkImportDAG([]listPkg{
		{ImportPath: modulePath + "/internal/node", Imports: []string{"net/http"}},
		{ImportPath: modulePath + "/internal/core", Imports: []string{"os"}},
		{ImportPath: modulePath + "/internal/daemon", Imports: []string{modulePath + "/internal/model/delivery"}},
		{ImportPath: modulePath + "/internal/wire", Imports: []string{modulePath + "/internal/store"}},
		{ImportPath: modulePath + "/internal/peer", Imports: []string{modulePath + "/internal/node"}},
	})
	if len(neg) != 5 {
		t.Fatalf("negative DAG check expected 5 violations, got %d: %v", len(neg), neg)
	}
}

func checkCryptoAndRNG(files []parsedFile, checkAllowlist bool) []string {
	var errs []string
	nonCryptoRandAllow := map[string]bool{
		"internal/node/sched_net.go": true,
		"internal/remote/keeper.go":  true,
	}
	usedAllow := map[string]bool{}
	for _, pf := range files {
		hasLegacyComment := false
		for _, cg := range pf.file.Comments {
			for _, c := range cg.List {
				if strings.HasPrefix(c.Text, "// a2p2:legacy-crypto: ") && len(strings.TrimSpace(strings.TrimPrefix(c.Text, "// a2p2:legacy-crypto: "))) > 0 {
					hasLegacyComment = true
				}
			}
		}
		for _, imp := range pf.file.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			pos := pf.fset.Position(imp.Pos())
			if (path == "crypto/ed25519" || path == "crypto/sha256") && !hasLegacyComment {
				errs = append(errs, fmt.Sprintf(
					"[ARCH: legacy-crypto] %s:%d imports %q without '// a2p2:legacy-crypto: <reason>'. Why: wire v3 (D75) retired Ed25519 and SHA-256 in favor of ML-DSA-87 + P-384 and SHA-384. Fix: use internal/core keys/hashes, or add '// a2p2:legacy-crypto: <reason>' if reading legacy state.",
					pf.rel, pos.Line, path))
			}
			if path == "math/rand" || path == "math/rand/v2" {
				if nonCryptoRandAllow[pf.rel] {
					usedAllow[pf.rel] = true
				} else if !strings.HasPrefix(pf.rel, "internal/model/") {
					errs = append(errs, fmt.Sprintf(
						"[ARCH: crypto-rng] %s:%d imports %q. Why: security-sensitive paths must use crypto/rand. Fix: switch to crypto/rand, or add this file to nonCryptoRandAllow if used solely for non-security jitter.",
						pf.rel, pos.Line, path))
				}
			}
		}
		if pf.rel != "internal/core/keys.go" {
			ast.Inspect(pf.file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if id, ok := sel.X.(*ast.Ident); ok && (id.Name == "ecdsa" || id.Name == "mldsa") && strings.HasPrefix(sel.Sel.Name, "Verify") {
					pos := pf.fset.Position(call.Pos())
					errs = append(errs, fmt.Sprintf(
						"[ARCH: composite-verify] %s:%d calls %s.%s directly. Why: single-half verification breaks composite ML-DSA-87 + P-384 signatures. Fix: call (*core.PublicKey).Verify instead.",
						pf.rel, pos.Line, id.Name, sel.Sel.Name))
				}
				return true
			})
		}
	}
	if checkAllowlist {
		for k := range nonCryptoRandAllow {
			if !usedAllow[k] {
				errs = append(errs, fmt.Sprintf("[ARCH: stale-allowlist] nonCryptoRandAllow entry %q no longer matches any math/rand import. Fix: remove it from internal/archtest/arch_test.go.", k))
			}
		}
	}
	return errs
}

func TestCryptoAndRNGHygiene(t *testing.T) {
	// Programs under testdata are built and run by tests, so they are checked too.
	files := walkGo(t, repoRoot(t), []string{".git"}, "cmd", "internal")
	for _, msg := range checkCryptoAndRNG(files, true) {
		t.Error(msg)
	}

	neg := checkCryptoAndRNG([]parsedFile{
		parseSnippet(t, "internal/peer/bad.go", `package peer
import (
	"crypto/sha256"
	"math/rand/v2"
	"crypto/ecdsa"
)
func bad() { _ = sha256.New(); _ = rand.Int(); ecdsa.VerifyASN1(nil, nil, nil) }`),
	}, false)
	if len(neg) != 3 {
		t.Fatalf("negative crypto check expected 3 violations, got %d: %v", len(neg), neg)
	}
	for comment, want := range map[string]int{"// a2p2:legacy-crypto: reads an old home": 0, "// a2p2:legacy-crypto:  ": 1} {
		got := checkCryptoAndRNG([]parsedFile{parseSnippet(t, "internal/peer/old.go",
			comment+"\npackage peer\n\nimport _ \"crypto/ed25519\"\n")}, false)
		if len(got) != want {
			t.Errorf("%q: %d violations, want %d: %v", comment, len(got), want, got)
		}
	}
}

func checkNoDefaultHTTPClient(files []parsedFile) []string {
	var errs []string
	for _, pf := range files {
		ast.Inspect(pf.file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok || id.Name != "http" {
				return true
			}
			switch sel.Sel.Name {
			case "DefaultClient", "DefaultTransport", "Get", "Post", "PostForm", "Head":
				pos := pf.fset.Position(sel.Pos())
				errs = append(errs, fmt.Sprintf(
					"[ARCH: bounded-http-client] %s:%d uses http.%s. Why: default net/http clients omit mandatory timeouts, TLS pinning, and redirect limits. Fix: construct an explicit *http.Client with timeouts and CheckRedirect.",
					pf.rel, pos.Line, sel.Sel.Name))
			}
			return true
		})
	}
	return errs
}

func TestNoDefaultHTTPClient(t *testing.T) {
	files := walkProdGo(t, repoRoot(t), "cmd", "internal")
	for _, msg := range checkNoDefaultHTTPClient(files) {
		t.Error(msg)
	}
	neg := checkNoDefaultHTTPClient([]parsedFile{
		parseSnippet(t, "internal/peer/bad.go", `package peer
import "net/http"
func bad() { _, _ = http.Get("https://example.com"); _ = http.DefaultClient }`),
	})
	if len(neg) != 2 {
		t.Fatalf("negative default HTTP check expected 2 violations, got %d: %v", len(neg), neg)
	}
}

func checkStoreExportedTransactions(files []parsedFile, checkAllowlist bool) []string {
	var errs []string

	directDBAllow := map[string]bool{
		"Close":      true,
		"Scrub":      true,
		"Check":      true,
		"MarkActive": true,
		"View":       true,
	}
	seenMethods := map[string]bool{}
	for _, pf := range files {
		if !strings.HasPrefix(pf.rel, "internal/store/") {
			continue
		}
		for _, decl := range pf.file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || len(fn.Recv.List) == 0 || !fn.Name.IsExported() || fn.Body == nil {
				continue
			}
			if !isStoreReceiver(fn.Recv.List[0].Type) {
				continue
			}
			seenMethods[fn.Name.Name] = true
			if directDBAllow[fn.Name.Name] {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				switch sel.Sel.Name {
				case "Exec", "ExecContext", "Begin", "BeginTx":
					if inner, ok := sel.X.(*ast.SelectorExpr); ok && inner.Sel.Name == "db" {
						pos := pf.fset.Position(call.Pos())
						errs = append(errs, fmt.Sprintf(
							"[ARCH: store-one-tx] %s:%d (*Store).%s calls s.db.%s directly. Why: every exported Store mutation must run inside one transaction (AGENTS.md). Fix: wrap in s.tx(ctx, ...) or s.gated(ctx, ...).",
							pf.rel, pos.Line, fn.Name.Name, sel.Sel.Name))
					}
				}
				return true
			})
		}
	}
	if checkAllowlist {
		for m := range directDBAllow {
			if !seenMethods[m] {
				errs = append(errs, fmt.Sprintf("[ARCH: stale-allowlist] directDBAllow entry (*Store).%s no longer exists. Fix: remove it from internal/archtest/arch_test.go.", m))
			}
		}
	}
	return errs
}

func isStoreReceiver(expr ast.Expr) bool {
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	id, ok := expr.(*ast.Ident)
	return ok && id.Name == "Store"
}

func TestStoreExportedMethodsUseTransactions(t *testing.T) {
	files := walkProdGo(t, repoRoot(t), "internal/store")
	for _, msg := range checkStoreExportedTransactions(files, true) {
		t.Error(msg)
	}
	neg := checkStoreExportedTransactions([]parsedFile{
		parseSnippet(t, "internal/store/bad.go", `package store
func (s *Store) BadWrite() { s.db.Exec("DELETE FROM rooms") }`),
	}, false)
	if len(neg) != 1 {
		t.Fatalf("negative store-tx check expected 1 violation, got %d: %v", len(neg), neg)
	}
}

func checkPeerJSONDecoding(files []parsedFile, checkAllowlist bool) []string {
	var errs []string

	allowFuncs := map[string]bool{
		"internal/peer/join_server.go:joinOp":   true,
		"internal/peer/files_client.go:GetFile": true,
		"internal/peer/files_client.go:PutFile": true,
	}
	usedAllow := map[string]bool{}
	for _, pf := range files {
		if !strings.HasPrefix(pf.rel, "internal/peer/") {
			continue
		}
		jsonAlias := ""
		for _, imp := range pf.file.Imports {
			if p, _ := strconv.Unquote(imp.Path.Value); p == "encoding/json" {
				if imp.Name != nil {
					jsonAlias = imp.Name.Name
				} else {
					jsonAlias = "json"
				}
			}
		}
		if jsonAlias == "" || jsonAlias == "_" {
			continue
		}
		inspectBody := func(scope string, node ast.Node) {
			key := pf.rel + ":" + scope
			ast.Inspect(node, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if id, ok := sel.X.(*ast.Ident); ok && id.Name == jsonAlias && (sel.Sel.Name == "Unmarshal" || sel.Sel.Name == "NewDecoder") {
					if allowFuncs[key] {
						usedAllow[key] = true
						return true
					}
					pos := pf.fset.Position(call.Pos())
					errs = append(errs, fmt.Sprintf(
						"[ARCH: peer-strict-json] %s:%d (%s) calls %s.%s in internal/peer. Why: untrusted peer JSON must be size-bounded and decoded through strict wire validators in internal/core or internal/wire. Fix: delegate wire decoding to internal/wire or explicitly allowlist a bounded function.",
						pf.rel, pos.Line, scope, jsonAlias, sel.Sel.Name))
				}
				return true
			})
		}
		for _, decl := range pf.file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Body != nil {
					inspectBody(d.Name.Name, d.Body)
				}
			case *ast.GenDecl:
				inspectBody("<init>", d)
			}
		}
	}
	if checkAllowlist {
		for k := range allowFuncs {
			if !usedAllow[k] {
				errs = append(errs, fmt.Sprintf("[ARCH: stale-allowlist] peer JSON allowlist entry %q no longer matches any json decode. Fix: remove it from internal/archtest/arch_test.go.", k))
			}
		}
	}
	return errs
}

func TestPeerJSONDecodingIsBounded(t *testing.T) {
	files := walkProdGo(t, repoRoot(t), "internal/peer")
	for _, msg := range checkPeerJSONDecoding(files, true) {
		t.Error(msg)
	}
	neg := checkPeerJSONDecoding([]parsedFile{
		parseSnippet(t, "internal/peer/join_server.go", `package peer
import "encoding/json"
func bad(b []byte) { var x any; _ = json.Unmarshal(b, &x) }`),
	}, false)
	if len(neg) != 1 {
		t.Fatalf("negative peer-json check expected 1 violation, got %d: %v", len(neg), neg)
	}
}

func checkHTTPServerReadHeaderTimeout(files []parsedFile) []string {
	var errs []string
	for _, pf := range files {
		if strings.HasPrefix(pf.rel, "internal/surfacetest/") {
			continue
		}
		ast.Inspect(pf.file, func(n ast.Node) bool {
			comp, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			sel, ok := comp.Type.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok || id.Name != "http" || sel.Sel.Name != "Server" {
				return true
			}
			hasTimeout := false
			for _, elt := range comp.Elts {
				kv, ok := elt.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "ReadHeaderTimeout" {
					hasTimeout = true
				}
			}
			if !hasTimeout {
				pos := pf.fset.Position(comp.Pos())
				errs = append(errs, fmt.Sprintf(
					"[ARCH: http-read-header-timeout] %s:%d constructs http.Server without ReadHeaderTimeout. Why: missing ReadHeaderTimeout exposes listeners to slowloris header stalls. Fix: set ReadHeaderTimeout explicitly on &http.Server{}.",
					pf.rel, pos.Line))
			}
			return true
		})
	}
	return errs
}

func TestHTTPServersSetReadHeaderTimeout(t *testing.T) {
	files := walkProdGo(t, repoRoot(t), "cmd", "internal")
	for _, msg := range checkHTTPServerReadHeaderTimeout(files) {
		t.Error(msg)
	}
	neg := checkHTTPServerReadHeaderTimeout([]parsedFile{
		parseSnippet(t, "internal/daemon/bad.go", `package daemon
import "net/http"
func bad() *http.Server { return &http.Server{Addr: ":0"} }`),
	})
	if len(neg) != 1 {
		t.Fatalf("negative http.Server check expected 1 violation, got %d: %v", len(neg), neg)
	}
}

func packageConsts(files []parsedFile) map[string]map[string]uint64 {
	byDir := map[string]map[string]uint64{}
	for _, pf := range files {
		dir := filepath.ToSlash(filepath.Dir(pf.rel))
		consts := byDir[dir]
		if consts == nil {
			consts = map[string]uint64{}
			byDir[dir] = consts
		}
		for _, decl := range pf.file.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST {
				continue
			}
			for _, spec := range gd.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok || len(vs.Names) == 0 || len(vs.Values) != 1 {
					continue
				}
				lit, ok := vs.Values[0].(*ast.BasicLit)
				if !ok || lit.Kind != token.INT {
					continue
				}
				v, err := strconv.ParseUint(lit.Value, 0, 32)
				if err != nil {
					continue
				}
				for _, name := range vs.Names {
					consts[name.Name] |= v
				}
			}
		}
	}
	return byDir
}

func modeValue(expr ast.Expr, consts map[string]uint64) (uint64, bool) {
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind != token.INT {
			return 0, false
		}
		v, err := strconv.ParseUint(e.Value, 0, 32)
		if err != nil {
			return 0, false
		}
		return v, true
	case *ast.Ident:
		if e.Obj != nil {
			if e.Obj.Kind != ast.Con {
				return 0, false
			}
			vs, ok := e.Obj.Decl.(*ast.ValueSpec)
			if !ok || len(vs.Values) != 1 {
				return 0, false
			}
			lit, ok := vs.Values[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.INT {
				return 0, false
			}
			v, err := strconv.ParseUint(lit.Value, 0, 32)
			if err != nil {
				return 0, false
			}
			return v, true
		}
		v, ok := consts[e.Name]
		return v, ok
	}
	return 0, false
}

func checkPrivateFilePerms(files []parsedFile) []string {
	var errs []string
	constsByDir := packageConsts(files)
	for _, pf := range files {
		consts := constsByDir[filepath.ToSlash(filepath.Dir(pf.rel))]
		ast.Inspect(pf.file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			var modeArg ast.Expr
			var maxPerm uint64
			var kind string
			switch {
			case id.Name == "os" && (sel.Sel.Name == "MkdirAll" || sel.Sel.Name == "Mkdir") && len(call.Args) == 2:
				modeArg, maxPerm, kind = call.Args[1], 0o700, "os."+sel.Sel.Name
			case id.Name == "os" && sel.Sel.Name == "Chmod" && len(call.Args) == 2:
				modeArg, maxPerm, kind = call.Args[1], 0o700, "os.Chmod"
			case id.Name == "os" && sel.Sel.Name == "WriteFile" && len(call.Args) == 3:
				modeArg, maxPerm, kind = call.Args[2], 0o600, "os.WriteFile"
			case (id.Name == "os" || id.Name == "root") && sel.Sel.Name == "OpenFile" && len(call.Args) == 3:
				modeArg, maxPerm, kind = call.Args[2], 0o600, id.Name+".OpenFile"
			default:
				return true
			}
			v, ok := modeValue(modeArg, consts)
			if !ok {
				return true
			}
			if v&^maxPerm != 0 {
				pos := pf.fset.Position(call.Pos())
				errs = append(errs, fmt.Sprintf(
					"[ARCH: private-perms] %s:%d calls %s with mode %#o (wider than %#o). Why: a2p2 home directories, keys, databases, and staged files must be owner-only. Fix: tighten the permission mode to %#o.",
					pf.rel, pos.Line, kind, v, maxPerm, maxPerm))
			}
			return true
		})
	}
	return errs
}

func TestPrivateFilePermissions(t *testing.T) {
	files := walkProdGo(t, repoRoot(t), "cmd", "internal")
	for _, msg := range checkPrivateFilePerms(files) {
		t.Error(msg)
	}
	neg := checkPrivateFilePerms([]parsedFile{
		parseSnippet(t, "internal/daemon/bad.go", `package daemon
import "os"
func bad() { _ = os.MkdirAll("/tmp/x", 0o755); _ = os.WriteFile("/tmp/y", nil, 0o644) }`),
	})
	if len(neg) != 2 {
		t.Fatalf("negative perms check expected 2 violations, got %d: %v", len(neg), neg)
	}

	consts := checkPrivateFilePerms([]parsedFile{
		parseSnippet(t, "internal/daemon/perms.go", `package daemon
import "os"
const (
	dirPerm              = 0o755
	filePerm os.FileMode = 0o644
	tightDir             = 0o700
)
func localOnly() {
	const localWide = 0o755
	_ = localWide
}`),
		parseSnippet(t, "internal/daemon/bad.go", `package daemon
import "os"
func bad() { _ = os.MkdirAll("/tmp/x", dirPerm); _ = os.WriteFile("/tmp/y", nil, filePerm); _ = os.MkdirAll("/tmp/z", tightDir); _ = os.MkdirAll("/tmp/w", localWide) }
func shadowed() {
	const tightDir = 0o755
	_ = os.MkdirAll("/tmp/shadow", tightDir)
}`),
		parseSnippet(t, "internal/daemon/perms_other.go", `package daemon
const dirPerm = 0o700`),
		parseSnippet(t, "internal/node/other.go", `package node
import "os"
func other(dirPerm os.FileMode) { _ = os.MkdirAll("/tmp/cross", dirPerm) }`),
	})
	if len(consts) != 3 {
		t.Fatalf("named-const perms check expected 3 violations, got %d: %v", len(consts), consts)
	}
}

func checkNoStdoutOrStdlibLog(files []parsedFile) []string {
	var errs []string
	for _, pf := range files {
		if !strings.HasPrefix(pf.rel, "internal/") {
			continue
		}
		for _, imp := range pf.file.Imports {
			if p, _ := strconv.Unquote(imp.Path.Value); p == "log" {
				pos := pf.fset.Position(imp.Pos())
				errs = append(errs, fmt.Sprintf(
					"[ARCH: mcp-stdout-isolation] %s:%d imports stdlib \"log\". Why: a2p2 mcp owns stdout and structured logs route through log/slog to stderr (AGENTS.md). Fix: use log/slog instead.",
					pf.rel, pos.Line))
			}
		}
		ast.Inspect(pf.file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			if id.Name == "os" && sel.Sel.Name == "Stdout" {
				pos := pf.fset.Position(sel.Pos())
				errs = append(errs, fmt.Sprintf(
					"[ARCH: mcp-stdout-isolation] %s:%d references os.Stdout. Why: a2p2 mcp and a2p2 hook own stdout for protocol frames (AGENTS.md). Fix: log via slog (stderr) or accept an explicit io.Writer.",
					pf.rel, pos.Line))
			}
			if id.Name == "fmt" && (sel.Sel.Name == "Print" || sel.Sel.Name == "Printf" || sel.Sel.Name == "Println") {
				pos := pf.fset.Position(sel.Pos())
				errs = append(errs, fmt.Sprintf(
					"[ARCH: mcp-stdout-isolation] %s:%d calls fmt.%s. Why: writing directly to stdout corrupts MCP JSON-RPC framing (AGENTS.md). Fix: log via slog or write to an injected io.Writer.",
					pf.rel, pos.Line, sel.Sel.Name))
			}
			return true
		})
	}
	return errs
}

func TestInternalPackagesDoNotWriteStdoutOrStdlibLog(t *testing.T) {
	files := walkProdGo(t, repoRoot(t), "internal")
	for _, msg := range checkNoStdoutOrStdlibLog(files) {
		t.Error(msg)
	}
	neg := checkNoStdoutOrStdlibLog([]parsedFile{
		parseSnippet(t, "internal/node/bad.go", `package node
import (
	"fmt"
	"log"
	"os"
)
func bad() { _ = os.Stdout; fmt.Println("hi"); log.Println("hi") }`),
	})
	if len(neg) != 3 {
		t.Fatalf("negative stdout/log check expected 3 violations, got %d: %v", len(neg), neg)
	}
}

func checkNoOpenTestInProd(files []parsedFile) []string {
	var errs []string
	for _, pf := range files {
		if pf.rel == "internal/store/store.go" || strings.HasPrefix(pf.rel, "internal/surfacetest/") {
			continue
		}
		ast.Inspect(pf.file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "OpenTest" {
				return true
			}
			pos := pf.fset.Position(sel.Pos())
			errs = append(errs, fmt.Sprintf(
				"[ARCH: durable-store-open] %s:%d calls OpenTest in production code. Why: store.OpenTest disables synchronous=FULL and is for non-durability tests only. Fix: call store.Open(path) instead.",
				pf.rel, pos.Line))
			return true
		})
	}
	return errs
}

func TestNoOpenTestInProd(t *testing.T) {
	files := walkProdGo(t, repoRoot(t), "cmd", "internal")
	for _, msg := range checkNoOpenTestInProd(files) {
		t.Error(msg)
	}
	neg := checkNoOpenTestInProd([]parsedFile{
		parseSnippet(t, "internal/daemon/bad.go", `package daemon
import "github.com/wallter/a2p2/internal/store"
func bad() { _, _ = store.OpenTest("/tmp/x.db") }`),
	})
	if len(neg) != 1 {
		t.Fatalf("negative OpenTest check expected 1 violation, got %d: %v", len(neg), neg)
	}
}

var vacuumWord = regexp.MustCompile(`(?i)(^|;)\s*vacuum\b`)

func checkNoVacuum(files []parsedFile) []string {
	var errs []string
	for _, pf := range files {
		ast.Inspect(pf.file, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s, err := strconv.Unquote(lit.Value)
			if err != nil || !vacuumWord.MatchString(s) {
				return true
			}
			pos := pf.fset.Position(lit.Pos())
			errs = append(errs, fmt.Sprintf(
				"[ARCH: no-vacuum] %s:%d has a string literal with the SQL keyword VACUUM. Why: records has an implicit rowid, and the marks of what agents have read (positions.go) and the newest-records window (records_seed.go) depend on rowid staying in arrival order; VACUUM may renumber it. Fix: do not compact the database; if space must be reclaimed, design it in DECISIONS.md first.",
				pf.rel, pos.Line))
			return true
		})
	}
	return errs
}

func TestNoVacuum(t *testing.T) {
	files := walkProdGo(t, repoRoot(t), "cmd", "internal")
	for _, msg := range checkNoVacuum(files) {
		t.Error(msg)
	}
	neg := checkNoVacuum([]parsedFile{
		parseSnippet(t, "internal/store/bad.go", `package store
func bad(db interface{ Exec(string, ...any) }) { db.Exec("VACUUM"); db.Exec(`+"`"+`vacuum into ?`+"`"+`, "x") }`),
	})
	if len(neg) != 2 {
		t.Fatalf("negative VACUUM check expected 2 violations, got %d: %v", len(neg), neg)
	}
	pos := checkNoVacuum([]parsedFile{
		parseSnippet(t, "internal/store/ok.go", `package store
func ok(db interface{ Exec(string, ...any) }) { db.Exec("PRAGMA auto_vacuum = INCREMENTAL"); _ = errors.New("never run VACUUM here") }`),
	})
	if len(pos) != 0 {
		t.Fatalf("positive VACUUM check expected 0 violations, got %d: %v", len(pos), pos)
	}
}

func firstCallPos(fset *token.FileSet, body *ast.BlockStmt, match func(*ast.CallExpr) bool) token.Pos {
	var first token.Pos
	ast.Inspect(body, func(n ast.Node) bool {
		switch n.(type) {
		case *ast.DeferStmt, *ast.GoStmt:
			return false
		}
		ce, ok := n.(*ast.CallExpr)
		if !ok || !match(ce) {
			return true
		}
		if !first.IsValid() || ce.Pos() < first {
			first = ce.Pos()
		}
		return true
	})
	return first
}

func callNameMatches(ce *ast.CallExpr, name string) bool {
	switch fn := ce.Fun.(type) {
	case *ast.Ident:
		return fn.Name == name
	case *ast.SelectorExpr:
		return fn.Sel.Name == name
	}
	return false
}

func selectorCallMatches(ce *ast.CallExpr, pkg, fn string) bool {
	sel, ok := ce.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != fn {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == pkg
}

func checkStoreSyncsBlobsBeforeRows(files []parsedFile) []string {
	type rule struct {
		file, fn, before, after string
		matchBefore, matchAfter func(*ast.CallExpr) bool
	}
	rules := []rule{
		{"internal/store/files_send.go", "putBlob", ".Sync()", "os.Rename",
			func(ce *ast.CallExpr) bool { return callNameMatches(ce, "Sync") },
			func(ce *ast.CallExpr) bool { return selectorCallMatches(ce, "os", "Rename") }},
		{"internal/store/files_send.go", "copyApproved", ".Sync()", "os.Rename",
			func(ce *ast.CallExpr) bool { return callNameMatches(ce, "Sync") },
			func(ce *ast.CallExpr) bool { return selectorCallMatches(ce, "os", "Rename") }},
		{"internal/store/files_send.go", "WriteWithFiles", "syncDir", "s.tx",
			func(ce *ast.CallExpr) bool { return callNameMatches(ce, "syncDir") },
			func(ce *ast.CallExpr) bool { return selectorCallMatches(ce, "s", "tx") }},
		{"internal/store/files_part.go", "CommitPart", "syncDir", "holdTx",
			func(ce *ast.CallExpr) bool { return callNameMatches(ce, "syncDir") },
			func(ce *ast.CallExpr) bool { return callNameMatches(ce, "holdTx") }},
	}
	var errs []string
	for _, r := range rules {
		found := false
		for _, pf := range files {
			if pf.rel != r.file {
				continue
			}
			for _, decl := range pf.file.Decls {
				fd, ok := decl.(*ast.FuncDecl)
				if !ok || fd.Name.Name != r.fn || fd.Body == nil {
					continue
				}
				found = true
				pBefore := firstCallPos(pf.fset, fd.Body, r.matchBefore)
				pAfter := firstCallPos(pf.fset, fd.Body, r.matchAfter)
				if !pBefore.IsValid() || !pAfter.IsValid() || pBefore >= pAfter {
					pos := pf.fset.Position(fd.Pos())
					errs = append(errs, fmt.Sprintf(
						"[ARCH: blob-sync-before-row] %s:%d %s must call %s before %s. Why: blob bytes must be durable before any database row references them (especially on macOS where SQLite commit does not flush drive write caches for separate files). Fix: keep %s strictly before %s.",
						pf.rel, pos.Line, r.fn, r.before, r.after, r.before, r.after))
				}
			}
		}
		if !found {
			errs = append(errs, fmt.Sprintf("[ARCH: stale-guard] %s is not in %s, so the blob-sync rule checks nothing. Fix: give the rule the new name (internal/archtest).", r.fn, r.file))
		}
	}
	return errs
}

func TestStoreSyncsBlobsBeforeRows(t *testing.T) {
	files := walkProdGo(t, repoRoot(t), "internal/store")
	for _, msg := range checkStoreSyncsBlobsBeforeRows(files) {
		t.Error(msg)
	}
	neg := checkStoreSyncsBlobsBeforeRows([]parsedFile{
		parseSnippet(t, "internal/store/files_send.go", `package store
import "os"
type Store struct{}
func (s *Store) putBlob(f interface{ Sync() error }) { defer f.Sync(); _ = os.Rename("a", "b") }
func (s *Store) copyApproved(f interface{ Sync() error }) { go f.Sync(); _ = os.Rename("a", "b") }
func (s *Store) WriteWithFiles() { s.tx(); syncDir("d") }`),
	})
	if len(neg) != 4 { // the three bad orders, and CommitPart is not there
		t.Fatalf("negative blob-sync check expected 3 violations, got %d: %v", len(neg), neg)
	}
}

func hasFieldLock(node ast.Node, field string) token.Pos {
	return hasFieldCall(node, field, "Lock")
}

func hasFieldCall(node ast.Node, field, method string) token.Pos {
	var found token.Pos
	ast.Inspect(node, func(n ast.Node) bool {
		if found.IsValid() {
			return false
		}
		ce, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := ce.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != method {
			return true
		}
		inner, ok := sel.X.(*ast.SelectorExpr)
		if ok && inner.Sel.Name == field {
			found = ce.Pos()
			return false
		}
		return true
	})
	return found
}

func hasOverlapLocks(body *ast.BlockStmt) bool {
	held := map[string]bool{}
	deferred := map[string]bool{}
	overlap := false
	var walk func([]ast.Stmt)
	walk = func(stmts []ast.Stmt) {
		for _, st := range stmts {
			if overlap {
				return
			}
			if ds, ok := st.(*ast.DeferStmt); ok {
				for _, field := range []string{"fileMu", "stageMu"} {
					if hasFieldCall(ds.Call, field, "Unlock").IsValid() {
						deferred[field] = true
					}
				}
				continue
			}
			for _, field := range []string{"fileMu", "stageMu"} {
				if hasFieldCall(st, field, "Unlock").IsValid() {
					held[field] = false
				}
				if hasFieldCall(st, field, "Lock").IsValid() {
					held[field] = true
					if held["fileMu"] && held["stageMu"] {
						overlap = true
						return
					}
				}
			}
			ast.Inspect(st, func(n ast.Node) bool {
				if n == st {
					return true
				}
				if blk, ok := n.(*ast.BlockStmt); ok {
					savedHeld := map[string]bool{"fileMu": held["fileMu"], "stageMu": held["stageMu"]}
					walk(blk.List)
					if !deferred["fileMu"] && !held["fileMu"] {
						savedHeld["fileMu"] = false
					}
					if !deferred["stageMu"] && !held["stageMu"] {
						savedHeld["stageMu"] = false
					}
					held = savedHeld
					return false
				}
				return true
			})
		}
	}
	walk(body.List)
	return overlap
}

func localFuncLits(body *ast.BlockStmt) map[string]*ast.FuncLit {
	lits := map[string]*ast.FuncLit{}
	ast.Inspect(body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.AssignStmt:
			for i := 0; i < len(x.Lhs) && i < len(x.Rhs); i++ {
				id, ok1 := x.Lhs[i].(*ast.Ident)
				fl, ok2 := x.Rhs[i].(*ast.FuncLit)
				if ok1 && ok2 {
					lits[id.Name] = fl
				}
			}
		case *ast.ValueSpec:
			for i := 0; i < len(x.Names) && i < len(x.Values); i++ {
				if fl, ok := x.Values[i].(*ast.FuncLit); ok {
					lits[x.Names[i].Name] = fl
				}
			}
		}
		return true
	})
	return lits
}

func checkStoreLockOrder(files []parsedFile) []string {
	var errs []string
	for _, pf := range files {
		if !strings.HasPrefix(pf.rel, "internal/store/") {
			continue
		}
		for _, decl := range pf.file.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			if hasOverlapLocks(fd.Body) {
				pos := pf.fset.Position(fd.Pos())
				errs = append(errs, fmt.Sprintf(
					"[ARCH: store-lock-order] %s:%d %s acquires both fileMu and stageMu without releasing the first. Why: INVARIANT [K4] forbids holding fileMu and stageMu together to prevent deadlocks. Fix: release the first lock before taking the second.",
					pf.rel, pos.Line, fd.Name.Name))
			}
			lits := localFuncLits(fd.Body)
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				ce, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := ce.Fun.(*ast.SelectorExpr)
				if !ok || (sel.Sel.Name != "tx" && sel.Sel.Name != "View" && sel.Sel.Name != "gated") {
					return true
				}
				for _, arg := range ce.Args {
					var fl *ast.FuncLit
					switch a := arg.(type) {
					case *ast.FuncLit:
						fl = a
					case *ast.Ident:
						fl = lits[a.Name]
					}
					if fl == nil {
						continue
					}
					for _, lock := range []string{"fileMu", "stageMu"} {
						if lp := hasFieldLock(fl.Body, lock); lp.IsValid() {
							pos := pf.fset.Position(lp)
							errs = append(errs, fmt.Sprintf(
								"[ARCH: store-lock-order] %s:%d acquires %s inside %s closure. Why: INVARIANT [K4] requires fileMu/stageMu strictly outside DB transactions. Fix: take %s before calling %s.",
								pf.rel, pos.Line, lock, sel.Sel.Name, lock, sel.Sel.Name))
						}
					}
				}
				return true
			})
		}
	}
	return errs
}

func TestStoreLockOrder(t *testing.T) {
	files := walkProdGo(t, repoRoot(t), "internal/store")
	for _, msg := range checkStoreLockOrder(files) {
		t.Error(msg)
	}
	neg := checkStoreLockOrder([]parsedFile{
		parseSnippet(t, "internal/store/bad.go", `package store
type mu struct{ Lock, Unlock func() }
type Store struct{ fileMu, stageMu mu }
func (s *Store) both() { s.fileMu.Lock(); defer s.fileMu.Unlock(); s.stageMu.Lock() }
func (s *Store) insideTx() { s.tx(func() { s.fileMu.Lock() }) }
func (s *Store) namedCallback() { fn := func() { s.stageMu.Lock() }; s.tx(fn) }`),
	})
	if len(neg) != 3 {
		t.Fatalf("negative store-lock-order check expected 3 violations, got %d: %v", len(neg), neg)
	}
	pos := checkStoreLockOrder([]parsedFile{
		parseSnippet(t, "internal/store/ok.go", `package store
type mu struct{ Lock, Unlock func() }
type Store struct{ fileMu, stageMu mu }
func (s *Store) sequential() { s.fileMu.Lock(); s.fileMu.Unlock(); s.stageMu.Lock(); s.stageMu.Unlock() }`),
	})
	if len(pos) != 0 {
		t.Fatalf("positive sequential store-lock-order check expected 0 violations, got %d: %v", len(pos), pos)
	}
}

func hasFlagIdent(expr ast.Expr, names ...string) bool {
	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		if found {
			return false
		}
		switch v := n.(type) {
		case *ast.Ident:
			for _, name := range names {
				if v.Name == name {
					found = true
					return false
				}
			}
		case *ast.SelectorExpr:
			for _, name := range names {
				if v.Sel.Name == name {
					found = true
					return false
				}
			}
		}
		return true
	})
	return found
}

func checkStoreNoUnsafeOpen(files []parsedFile, checkAllowlist bool) []string {
	var errs []string
	allow := map[string]string{
		"internal/store/files_unix.go:syncDir": "fsyncs a verified directory path",
		"internal/store/schema.go:readSchema":  "reads the 100-byte SQLite header after Lstat regular-file check on the database path",
		"internal/store/files.go:fileSHA384":   "hashes an existing agent copy path opened with oNoFollow|oNonBlock and regular-file check",
	}
	usedAllow := map[string]bool{}
	for _, pf := range files {
		if !strings.HasPrefix(pf.rel, "internal/store/") {
			continue
		}
		for _, decl := range pf.file.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) == 0 {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				id, ok := sel.X.(*ast.Ident)
				if !ok {
					return true
				}
				if id.Name != "os" {
					if sel.Sel.Name == "OpenFile" && len(call.Args) >= 2 && hasFlagIdent(call.Args[1], "oNoFollow") {
						pos := pf.fset.Position(call.Pos())
						errs = append(errs, fmt.Sprintf(
							"[ARCH: store-root-nofollow-noop] %s:%d (%s) calls %s.OpenFile with oNoFollow. Why: os.Root.OpenFile retries intra-root symlinks even with O_NOFOLLOW. Fix: call openLeafNoFollow(root, ...) instead.",
							pf.rel, pos.Line, fd.Name.Name, id.Name))
					}
					return true
				}
				if sel.Sel.Name != "Open" && sel.Sel.Name != "OpenFile" {
					return true
				}
				if sel.Sel.Name == "OpenFile" && len(call.Args) >= 2 &&
					hasFlagIdent(call.Args[1], "O_CREATE") && hasFlagIdent(call.Args[1], "O_EXCL") {
					return true
				}
				key := pf.rel + ":" + fd.Name.Name
				if why, ok := allow[key]; ok && why != "" {
					usedAllow[key] = true
					return true
				}
				pos := pf.fset.Position(call.Pos())
				errs = append(errs, fmt.Sprintf(
					"[ARCH: store-no-unsafe-open] %s:%d (%s) calls os.%s without exclusive create (O_CREATE|O_EXCL). Why: direct path opens follow symlinks (including parent-dir and relative sibling links) or block on FIFOs. Fix: use s.openStoreLeaf(...) or openLeafNoFollow(...).",
					pf.rel, pos.Line, fd.Name.Name, sel.Sel.Name))
				return true
			})
		}
	}
	if checkAllowlist {
		for k := range allow {
			if !usedAllow[k] {
				errs = append(errs, fmt.Sprintf("[ARCH: stale-allowlist] store open allowlist entry %q no longer matches any call. Fix: remove it from internal/archtest/arch_test.go.", k))
			}
		}
	}
	return errs
}

func TestStoreDoesNotOpenWithoutNoFollow(t *testing.T) {
	files := walkProdGo(t, repoRoot(t), "internal/store")
	for _, msg := range checkStoreNoUnsafeOpen(files, true) {
		t.Error(msg)
	}
	neg := checkStoreNoUnsafeOpen([]parsedFile{
		parseSnippet(t, "internal/store/bad.go", `package store
import "os"
func (s *Store) Bad(root *os.Root) {
	_, _ = os.Open(s.abs("x"))
	_, _ = os.Open(s.blobPath("r", "h"))
	p := s.abs("part")
	_, _ = os.OpenFile(p, os.O_RDWR|os.O_CREATE, 0o600)
	_, _ = os.OpenFile(p, os.O_RDONLY|oNoFollow, 0)
	_, _ = os.OpenFile(p, os.O_RDONLY|os.O_EXCL, 0)
	_, _ = root.OpenFile("x", os.O_RDONLY|oNoFollow, 0)
	_, _ = os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
}`),
	}, false)
	if len(neg) != 6 {
		t.Fatalf("negative store unsafe-open check expected 6 violations, got %d: %v", len(neg), neg)
	}
}

func displayName(f *ast.File) string {
	for _, imp := range f.Imports {
		if strings.Trim(imp.Path.Value, `"`) != "github.com/wallter/a2p2/internal/display" {
			continue
		}
		if imp.Name != nil {
			return imp.Name.Name
		}
		return "display"
	}
	return ""
}

func displaySel(e ast.Expr, pkg string) (*ast.SelectorExpr, bool) {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok || pkg == "" {
		return nil, false
	}
	id, ok := sel.X.(*ast.Ident)
	return sel, ok && id.Name == pkg && id.Obj == nil
}

func isDisplayCall(e ast.Expr, pkg string) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	if _, ok := displaySel(call.Fun, pkg); !ok {
		return false
	}
	for _, a := range call.Args {
		if _, ok := a.(*ast.Ident); !ok {
			return false
		}
	}
	return true
}

func checkNoDisplayReexport(files []parsedFile) []string {
	const why = "Why: internal/display is the one home of text escaping; a re-export layer hides the dependency and duplicates its interface."
	var errs []string
	for _, pf := range files {
		if strings.HasPrefix(pf.rel, "internal/display/") {
			continue
		}
		pkg := displayName(pf.file)
		if pkg == "" || pkg == "_" || pkg == "." {
			continue
		}
		report := func(n ast.Node, what string) {
			pos := pf.fset.Position(n.Pos())
			errs = append(errs, fmt.Sprintf("[ARCH: no-display-reexport] %s:%d %s. %s Fix: import internal/display and use it directly.", pf.rel, pos.Line, what, why))
		}
		for _, decl := range pf.file.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch sp := spec.(type) {
					case *ast.TypeSpec:
						if !sp.Assign.IsValid() || !sp.Name.IsExported() {
							continue
						}
						if sel, ok := displaySel(sp.Type, pkg); ok {
							report(sp, "aliases display."+sel.Sel.Name+" as "+sp.Name.Name)
						}
					case *ast.ValueSpec:
						for i, name := range sp.Names {
							if !name.IsExported() || i >= len(sp.Values) {
								continue
							}
							if sel, ok := displaySel(sp.Values[i], pkg); ok {
								report(name, "binds display."+sel.Sel.Name+" to "+name.Name)
							}
						}
					}
				}
			case *ast.FuncDecl:
				if d.Body == nil || len(d.Body.List) != 1 || !d.Name.IsExported() {
					continue
				}
				forwards := false
				switch st := d.Body.List[0].(type) {
				case *ast.ReturnStmt:
					forwards = len(st.Results) == 1 && isDisplayCall(st.Results[0], pkg)
				case *ast.ExprStmt:
					forwards = isDisplayCall(st.X, pkg)
				}
				if forwards {
					report(d, "func "+d.Name.Name+" only forwards to internal/display")
				}
			}
		}
	}
	return errs
}

func TestNoDisplayReexport(t *testing.T) {
	files := walkProdGo(t, repoRoot(t), "cmd", "internal")
	for _, msg := range checkNoDisplayReexport(files) {
		t.Error(msg)
	}
	neg := checkNoDisplayReexport([]parsedFile{
		parseSnippet(t, "internal/node/escape.go", `package node
import "github.com/wallter/a2p2/internal/display"
type Part = display.Part
func Isolate(s string) string { return display.Isolate(s) }
func Note(s string) { display.EscapeDisplay(s) }
var Hidden = display.Hidden`),
		parseSnippet(t, "internal/web/alias.go", `package web
import d "github.com/wallter/a2p2/internal/display"
func Isolate(s string) string { return d.Isolate(s) }`),
	})
	if len(neg) != 5 {
		t.Fatalf("negative display re-export check expected 5 violations, got %d: %v", len(neg), neg)
	}
	pos := checkNoDisplayReexport([]parsedFile{
		parseSnippet(t, "internal/node/ok.go", `package node
import "github.com/wallter/a2p2/internal/display"
type part = display.Part
func esc(s string) string { return display.EscapeDisplay(s) }
func Label(s string) string {
	if s == "" {
		return ""
	}
	return display.Isolate(s)
}
type labeler struct{}
func (labeler) Isolate(s string) string { return s }
func Shadow(display labeler, s string) string { return display.Isolate(s) }`),
	})
	if len(pos) != 0 {
		t.Fatalf("positive display re-export check expected 0 violations, got %d: %v", len(pos), pos)
	}
}
