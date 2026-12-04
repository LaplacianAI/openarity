package testhttp

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// No test in the brain builds an http.Client without a Transport, which
// would share http.DefaultTransport with every parallel test. Lint cannot
// see a field left out of a literal, so this test reads the brain's tests.
func TestNoTestBuildsAClientOnTheSharedTransport(t *testing.T) {
	t.Parallel()

	var found []string
	err := filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "node_modules" || strings.HasPrefix(d.Name(), ".")) && path != "../.." {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		found = append(found, sharedClients(t, path)...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) > 0 {
		t.Errorf("tests build an http.Client with no Transport, on the shared one; use testhttp.IsolatedClient(t):\n%s",
			strings.Join(found, "\n"))
	}
}

// The guard finds what it is meant to, and passes what it is not.
func TestTheGuardFindsAClientWithNoTransport(t *testing.T) {
	t.Parallel()

	src := `package x
import "net/http"
var a = &http.Client{}
var b = &http.Client{Timeout: 1}
var c = &http.Client{Transport: nil}
var d = http.Client{}
`
	got := clientsWithoutTransport(t, "x_test.go", src)
	if len(got) != 3 || !strings.HasSuffix(got[0], ":3") || !strings.HasSuffix(got[1], ":4") || !strings.HasSuffix(got[2], ":6") {
		t.Errorf("found %v, want lines 3, 4 and 6", got)
	}
}

func sharedClients(t *testing.T, path string) []string {
	t.Helper()
	return clientsWithoutTransport(t, path, nil)
}

// clientsWithoutTransport is where src (or the file at path) builds an
// http.Client literal with no Transport field.
func clientsWithoutTransport(t *testing.T, path string, src any) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parsing %s: %v", path, err)
	}
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok || !isHTTPClient(lit.Type) {
			return true
		}
		for _, e := range lit.Elts {
			if kv, ok := e.(*ast.KeyValueExpr); ok {
				if id, ok := kv.Key.(*ast.Ident); ok && id.Name == "Transport" {
					return true
				}
			}
		}
		out = append(out, fset.Position(lit.Pos()).Filename+":"+itoa(fset.Position(lit.Pos()).Line))
		return true
	})
	return out
}

func isHTTPClient(e ast.Expr) bool {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Client" {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "http"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}
