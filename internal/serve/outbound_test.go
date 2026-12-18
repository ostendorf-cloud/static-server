// SPDX-License-Identifier: Apache-2.0

package serve_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTheServerMakesNoOutboundCalls reads every Go file that ships in the
// binary and fails when one outside internal/health can open a connection or
// start an HTTP client. The health check calls the server itself.
func TestTheServerMakesNoOutboundCalls(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..")
	forbidden := map[string]bool{
		"http.Get": true, "http.Head": true, "http.Post": true, "http.PostForm": true, "http.DefaultClient": true,
		"http.Client": true, "http.DefaultTransport": true, "http.Transport": true,
		"net.Dial": true, "net.DialTimeout": true, "net.Dialer": true, "net.LookupHost": true, "net.LookupIP": true,
		"net.DefaultResolver": true, "net.Resolver": true, "tls.Dial": true, "tls.DialWithDialer": true, "tls.Dialer": true,
		"exec.Command": true, "exec.CommandContext": true,
	}
	var checked int
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "testdata" || d.Name() == ".git") {
			return filepath.SkipDir
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") ||
			strings.HasPrefix(rel, filepath.Join("internal", "health")) || strings.HasPrefix(rel, "scripts") {
			return nil
		}
		checked++
		file, err := parser.ParseFile(token.NewFileSet(), p, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if pkg, ok := sel.X.(*ast.Ident); ok && forbidden[pkg.Name+"."+sel.Sel.Name] {
				t.Errorf("%s uses %s.%s: only internal/health may call out", rel, pkg.Name, sel.Sel.Name)
			}
			return true
		})
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if checked < 8 {
		t.Errorf("only %d Go files were checked: the walk is wrong", checked)
	}
}
