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

const modulePrefix = "github.com/zhimoe/mote/"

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

// moduleImports maps each package directory (module-relative) to the internal
// packages its production files import.
func moduleImports(t *testing.T) map[string][]string {
	t.Helper()
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	pkgs := make(map[string][]string)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if path != root && (name == ".git" || name == "node_modules" || name == "dist" || name == "bin" || name == "website" || name == "sdk" || name == "examples") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		relDir, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		pkg := filepath.ToSlash(relDir)
		for _, imp := range f.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				return err
			}
			if strings.HasPrefix(p, modulePrefix) {
				pkgs[pkg] = append(pkgs[pkg], strings.TrimPrefix(p, modulePrefix))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk module: %v", err)
	}
	return pkgs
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

// checkAllowed reports any internal import that is not in the layer's explicit
// allowlist. Allowlists keep each layer honest: adding a dependency is a
// deliberate architectural decision, not an accident.
func checkAllowed(t *testing.T, pkgs map[string][]string, pkg string, allowed []string, reason string) {
	t.Helper()
	set := make(map[string]bool, len(allowed))
	for _, dep := range allowed {
		set[dep] = true
	}
	for _, dep := range pkgs[pkg] {
		if !set[dep] {
			t.Errorf("%s imports %s: %s", pkg, dep, reason)
		}
	}
}

func forbiddenPrefix(dep string, prefixes ...string) bool {
	for _, prefix := range prefixes {
		if dep == prefix || strings.HasPrefix(dep, prefix+"/") {
			return true
		}
	}
	return false
}

// The provider layer (internal/llm) speaks only normalized requests and
// protocol types. It must never know about the engine, tools, storage or a
// transport surface.
func TestProviderLayerBoundary(t *testing.T) {
	pkgs := moduleImports(t)
	checkAllowed(t, pkgs, "internal/llm",
		[]string{"internal/config", "internal/protocol"},
		"provider adapters may only depend on config and the protocol leaf")
}

// The agent runtime assembles engine, tools and extensions. It must not reach
// upward into transports, the CLI, or platform control planes.
func TestAgentRuntimeBoundary(t *testing.T) {
	pkgs := moduleImports(t)
	checkAllowed(t, pkgs, "internal/core/runtime", []string{
		"internal/config", "internal/core/engine", "internal/diff", "internal/instructions",
		"internal/llm", "internal/mcp", "internal/plugins", "internal/proc", "internal/protocol",
		"internal/sandbox", "internal/security", "internal/skills", "internal/store",
		"internal/tools", "internal/tools/browser", "internal/tools/codemode",
		"internal/tools/coding", "internal/tools/web", "internal/version", "internal/workspace",
	}, "runtime is the assembly layer; transports and CLI sit above it")
	checkAllowed(t, pkgs, "internal/core/sessionbus",
		[]string{"internal/protocol", "internal/store"},
		"session bus shares events and store cursors only")
}

// Tool packages are capability leaves. They may use lower-level libraries
// (workspace, sandbox, proc, security) but never the agent core, transports or
// the CLI composition root.
func TestToolLayerBoundary(t *testing.T) {
	pkgs := moduleImports(t)
	toolAllow := map[string][]string{
		"internal/tools":          {"internal/protocol"},
		"internal/tools/browser":  {"internal/config", "internal/proc", "internal/protocol", "internal/sandbox", "internal/security", "internal/tools", "internal/tools/web", "internal/workspace"},
		"internal/tools/codemode": {"internal/protocol", "internal/tools"},
		"internal/tools/coding":   {"internal/diff", "internal/proc", "internal/protocol", "internal/sandbox", "internal/tools", "internal/workspace"},
		"internal/tools/web":      {"internal/config", "internal/protocol", "internal/security", "internal/tools"},
	}
	for pkg := range pkgs {
		if pkg != "internal/tools" && !strings.HasPrefix(pkg, "internal/tools/") {
			continue
		}
		if allowed, ok := toolAllow[pkg]; ok {
			checkAllowed(t, pkgs, pkg, allowed, "tool packages are capability leaves")
			continue
		}
		for _, dep := range pkgs[pkg] {
			if forbiddenPrefix(dep, "internal/core", "internal/transport", "internal/cli", "internal/mcp", "internal/plugins", "platform", "pkg", "cmd") {
				t.Errorf("%s imports %s: new tool packages must stay capability leaves", pkg, dep)
			}
		}
	}
}

// Each transport surface is a peer. It may use the runtime, protocol and
// lower-level libraries, but never another transport or the CLI layer.
func TestTransportIsolation(t *testing.T) {
	pkgs := moduleImports(t)
	transportAllow := map[string][]string{
		"internal/transport/acp":      {"internal/config", "internal/core/engine", "internal/core/runtime", "internal/protocol", "internal/version"},
		"internal/transport/headless": {"internal/config", "internal/core/engine", "internal/core/runtime", "internal/protocol"},
		"internal/transport/httpapi":  {"internal/core/engine", "internal/core/runtime", "internal/core/sessionbus", "internal/protocol", "internal/store", "internal/version"},
		"internal/transport/rpc":      {"internal/core/engine", "internal/core/runtime", "internal/core/sessionbus", "internal/protocol", "internal/store"},
		"internal/transport/tui":      {"internal/clipboard", "internal/config", "internal/core/engine", "internal/core/runtime", "internal/protocol", "internal/security", "internal/tools", "internal/version", "internal/workspace"},
	}
	for pkg, allowed := range transportAllow {
		checkAllowed(t, pkgs, pkg, allowed, "transports depend on the runtime/protocol, not on peer transports or the CLI")
	}
	for pkg := range pkgs {
		if strings.HasPrefix(pkg, "internal/transport/") {
			if _, ok := transportAllow[pkg]; !ok {
				t.Errorf("%s is a new transport surface: declare its layering policy in TestTransportIsolation", pkg)
			}
		}
		for _, dep := range pkgs[pkg] {
			if strings.HasPrefix(dep, "internal/transport/") && dep != pkg && pkg != "internal/cli" && !strings.HasPrefix(pkg, "cmd/") {
				t.Errorf("%s imports transport %s: transports are peers and must not compose each other", pkg, dep)
			}
		}
	}
}

// internal/cli is the coding CLI composition root: it may assemble transports
// and the runtime, but nothing may import it except cmd entry points. The Go
// SDK facade (pkg/mote) stays below transports as well.
func TestCLIAndEntrypointBoundary(t *testing.T) {
	pkgs := moduleImports(t)
	checkAllowed(t, pkgs, "internal/cli", []string{
		"internal/config", "internal/core/runtime", "internal/mcp", "internal/protocol",
		"internal/security", "internal/transport/acp", "internal/transport/headless",
		"internal/transport/httpapi", "internal/transport/rpc", "internal/transport/tui",
		"internal/version", "internal/workspace",
	}, "the CLI composes transports and the runtime; it must not import the Go SDK facade or platform")
	checkAllowed(t, pkgs, "pkg/mote", []string{
		"internal/core/engine", "internal/core/runtime", "internal/llm", "internal/mcp", "internal/protocol", "internal/tools",
	}, "the Go SDK is a facade over the runtime and protocol")
	checkAllowed(t, pkgs, "platform/gateway",
		[]string{"internal/protocol"},
		"the gateway is an independent control plane; it must not import the agent core or transports")

	for pkg, deps := range pkgs {
		for _, dep := range deps {
			if dep == "internal/cli" && pkg != "cmd/mote" && pkg != "cmd/mote-server" {
				t.Errorf("%s imports internal/cli: only cmd entry points may assemble the CLI", pkg)
			}
			if dep == "pkg/mote" {
				t.Errorf("%s imports pkg/mote: the public SDK facade must not be an internal dependency", pkg)
			}
		}
	}
	checkAllowed(t, pkgs, "cmd/mote", []string{"internal/cli"}, "the binary entry point stays a thin shell")
	checkAllowed(t, pkgs, "cmd/mote-server", []string{"internal/cli"}, "the server entry point stays a thin shell")
	checkAllowed(t, pkgs, "cmd/mote-gateway", []string{"platform/gateway"}, "the gateway entry point stays a thin shell")
}
