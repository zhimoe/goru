package architecture

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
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
			p := strings.Trim(imp.Path.Value, `"`)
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

func TestV2ImportBoundaries(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}

	// 1. internal/protocol must not depend on runtime, engine, or transport.
	protoImports := collectPackageImports(t, filepath.Join(repoRoot, "internal", "protocol"))
	for file, imps := range protoImports {
		for _, imp := range imps {
			if strings.HasPrefix(imp, "internal/core/") || strings.HasPrefix(imp, "internal/transport/") {
				t.Errorf("protocol boundary violation: %s imports %s", file, imp)
			}
		}
	}

	// 2. internal/core/engine must not depend on transport or concrete tool implementations.
	engineImports := collectPackageImports(t, filepath.Join(repoRoot, "internal", "core", "engine"))
	forbiddenEnginePrefixes := []string{
		"internal/transport/",
		"internal/tools/coding",
		"internal/tools/web",
		"internal/tools/browser",
		"internal/tools/codemode",
		"internal/core/runtime",
	}
	for file, imps := range engineImports {
		for _, imp := range imps {
			for _, bad := range forbiddenEnginePrefixes {
				if imp == bad || strings.HasPrefix(imp, bad+"/") {
					t.Errorf("engine boundary violation: %s imports %s", file, imp)
				}
			}
		}
	}
}
