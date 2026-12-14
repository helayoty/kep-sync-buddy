package codefacts

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Decl is one top-level Go declaration. Methods are named "Recv.Method".
type Decl struct {
	Name  string
	Start int
	End   int
}

func recvName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return recvName(t.X)
	case *ast.IndexExpr:
		return recvName(t.X)
	case *ast.IndexListExpr:
		return recvName(t.X)
	case *ast.Ident:
		return t.Name
	}
	return ""
}

// GoDecls lists the top-level declarations of a Go file.
func GoDecls(filename string) ([]Decl, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filename, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	span := func(n ast.Node) (int, int) { return fset.Position(n.Pos()).Line, fset.Position(n.End()).Line }
	var out []Decl
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			name := d.Name.Name
			if d.Recv != nil && len(d.Recv.List) == 1 {
				name = recvName(d.Recv.List[0].Type) + "." + name
			}
			start, end := span(d)
			out = append(out, Decl{name, start, end})
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				start, end := span(spec)
				switch s := spec.(type) {
				case *ast.TypeSpec:
					out = append(out, Decl{s.Name.Name, start, end})
				case *ast.ValueSpec:
					for _, id := range s.Names {
						out = append(out, Decl{id.Name, start, end})
					}
				}
			}
		}
	}
	return out, nil
}

func isGo(path string) bool { return strings.HasSuffix(path, ".go") }

// EnclosingSymbol names the declaration that holds a line of a Go file. It
// returns "" for other files, since only Go symbols can be re-checked exactly.
func EnclosingSymbol(root, rel string, line int) string {
	if !isGo(rel) {
		return ""
	}
	decls, err := GoDecls(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return ""
	}
	for _, d := range decls {
		if d.Start <= line && line <= d.End {
			return d.Name
		}
	}
	return ""
}

// SymbolPresent reports whether a file still declares a symbol. Files that
// are not Go, or no longer parse, fall back to a text match on the last
// name component.
func SymbolPresent(root, rel, symbol string) bool {
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if isGo(rel) {
		if decls, err := GoDecls(abs); err == nil {
			for _, d := range decls {
				if d.Name == symbol {
					return true
				}
			}
			return false
		}
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return false
	}
	return strings.Contains(string(raw), symbol[strings.LastIndexByte(symbol, '.')+1:])
}

// skipDirs are trees that never define a component's own metrics.
var skipDirs = []string{".git", "_output", "vendor", "third_party", "testdata", "node_modules"}

// MetricFiles returns the Go files that define any of the named metrics,
// relative to root and sorted. Kubernetes components register metrics in a
// "metrics" package beside the code that records them, and no generated list
// of them exists in the tree any more. A definition carries the name without
// its subsystem, so a literal matches when it is the full name or the tail of
// it after an underscore.
func MetricFiles(root string, names []string) ([]string, error) {
	if len(names) == 0 {
		return nil, nil
	}
	var out []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && slices.Contains(skipDirs, d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		if filepath.Base(filepath.Dir(path)) != "metrics" && name != "metrics.go" {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if definesMetric(src, names) {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan metrics: %w", err)
	}
	slices.Sort(out)
	return out, nil
}

func definesMetric(src []byte, names []string) bool {
	var s scanner.Scanner
	fset := token.NewFileSet()
	s.Init(fset.AddFile("", fset.Base(), len(src)), src, nil, 0)
	for {
		_, tok, lit := s.Scan()
		if tok == token.EOF {
			return false
		}
		if tok != token.STRING {
			continue
		}
		val, err := strconv.Unquote(lit)
		if err != nil || val == "" {
			continue
		}
		// A bare word such as "total" would match half the tree.
		tail := strings.Contains(val, "_")
		if slices.ContainsFunc(names, func(n string) bool {
			return n == val || (tail && strings.HasSuffix(n, "_"+val))
		}) {
			return true
		}
	}
}
