package architecture

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const modulePrefix = "github.com/zhimoe/goru/"

func collectPackageImports(t *testing.T, dir string) map[string][]string {
	t.Helper()
	fset := token.NewFileSet()
	importsByFile := make(map[string][]string)

	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				return err
			}
			if strings.HasPrefix(p, modulePrefix) {
				importsByFile[path] = append(importsByFile[path], strings.TrimPrefix(p, modulePrefix))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
	return importsByFile
}

func allowedImport(layer, dep string) bool {
	switch layer {
	case "protocol":
		return false // Protocol is a leaf shared by every surface.
	case "core/engine":
		return dep == "internal/workspace" || dep == "internal/tools" || dep == "internal/config" || dep == "internal/llm" ||
			dep == "internal/plugins" || dep == "internal/protocol" || dep == "internal/security" || dep == "internal/store"
	case "store":
		return dep == "internal/protocol"
	default:
		return false
	}
}

func TestV2ImportBoundaries(t *testing.T) {
	for _, layer := range []string{"protocol", "core/engine", "store"} {
		for file, imports := range collectPackageImports(t, filepath.Join("..", "..", "internal", layer)) {
			for _, dep := range imports {
				if !allowedImport(layer, dep) {
					t.Errorf("%s imports %s outside the %s boundary", file, dep, layer)
				}
			}
		}
	}
}

func TestEngineImportRules(t *testing.T) {
	for dep, want := range map[string]bool{
		"internal/transport/httpapi": false, "internal/transport/future": false,
		"internal/tools/office": false, "internal/core/runtime": false,
		"internal/tools": true, "internal/protocol": true,
	} {
		if allowedImport("core/engine", dep) != want {
			t.Errorf("wrong engine import policy for %s", dep)
		}
	}
}
