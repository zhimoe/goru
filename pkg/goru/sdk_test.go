package goru_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestExportedAPINoUnnameableInternalTypes inspects pkg/goru's exported declarations to ensure
// no exported function, method, struct field, or interface signature leaks an internal/ package type
// directly (outside of explicit public type aliases).
func TestExportedAPINoUnnameableInternalTypes(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "sdk.go", nil, 0)
	if err != nil {
		t.Fatalf("parse sdk.go: %v", err)
	}

	internalPkgs := make(map[string]bool)
	for _, imp := range f.Imports {
		path := strings.Trim(imp.Path.Value, `"`)
		if strings.Contains(path, "/internal/") {
			name := filepath.Base(path)
			if imp.Name != nil {
				name = imp.Name.Name
			}
			internalPkgs[name] = true
		}
	}

	checkExpr := func(owner string, expr ast.Expr) {
		ast.Inspect(expr, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if id, ok := sel.X.(*ast.Ident); ok && internalPkgs[id.Name] {
					t.Errorf("exported API %s exposes internal package type %s.%s", owner, id.Name, sel.Sel.Name)
				}
			}
			return true
		})
	}

	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if !d.Name.IsExported() {
				continue
			}
			// Skip methods on unexported receiver types (e.g. internal adapters).
			if d.Recv != nil && len(d.Recv.List) > 0 {
				recvType := d.Recv.List[0].Type
				if star, ok := recvType.(*ast.StarExpr); ok {
					recvType = star.X
				}
				if id, ok := recvType.(*ast.Ident); ok && !id.IsExported() {
					continue
				}
			}
			checkExpr("func "+d.Name.Name, d.Type)
		case *ast.GenDecl:
			if d.Tok != token.TYPE {
				continue
			}
			for _, spec := range d.Specs {
				ts := spec.(*ast.TypeSpec)
				if !ts.Name.IsExported() || ts.Assign.IsValid() {
					// Explicit public type aliases (type X = protocol.X) are re-exported by design.
					continue
				}
				if st, ok := ts.Type.(*ast.StructType); ok {
					for _, field := range st.Fields.List {
						for _, name := range field.Names {
							if name.IsExported() {
								checkExpr("type "+ts.Name.Name+"."+name.Name, field.Type)
							}
						}
					}
					continue
				}
				checkExpr("type "+ts.Name.Name, ts.Type)
			}
		}
	}
}

// TestExternalModuleUsage verifies that a separate Go module importing ONLY github.com/zhimoe/goru/pkg/goru
// can implement Provider, register a custom Tool, and run a complete turn.
func TestExternalModuleUsage(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	extDir := t.TempDir()

	goMod := "module example.com/extconsumer\n\ngo 1.27.0\n\nrequire github.com/zhimoe/goru v0.0.0\n\nreplace github.com/zhimoe/goru => " + filepath.ToSlash(repoRoot) + "\n"
	if err := os.WriteFile(filepath.Join(extDir, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatal(err)
	}

	extTest := `package extconsumer

import (
	"context"
	"testing"

	"github.com/zhimoe/goru/pkg/goru"
)

type extProvider struct{ step int }

func (p *extProvider) Name() string { return "ext-mock" }

func (p *extProvider) Stream(_ context.Context, _ goru.ModelRequest, onDelta func(goru.ModelDelta)) (goru.ModelResponse, error) {
	p.step++
	if p.step == 1 {
		return goru.ModelResponse{
			ToolCalls: []goru.ToolCall{{
				ID:        "c1",
				Name:      "ext_echo",
				Arguments: map[string]any{"msg": "ping"},
			}},
		}, nil
	}
	if onDelta != nil {
		onDelta(goru.ModelDelta{Text: "pong"})
	}
	return goru.ModelResponse{Text: "pong", StopReason: "end_turn"}, nil
}

func TestExternalSDKTurn(t *testing.T) {
	ag, err := goru.New(t.Context(), goru.Options{
		Workspace:      t.TempDir(),
		InMemoryStore:  true,
		ApprovalMode:   "full-auto",
		DisableMCP:     true,
		EnableFiles:    true,
		CustomProvider: &extProvider{},
	})
	if err != nil {
		t.Fatalf("goru.New: %v", err)
	}
	defer ag.Close()

	if err := ag.RegisterTool(&goru.FuncTool{ToolName: "invalid", Risk: "typo"}); err == nil {
		t.Fatal("invalid risk accepted")
	}
	called := false
	ag.RegisterTool(&goru.FuncTool{
		ToolName: "ext_echo",
		ToolDesc: "Echo tool",
		Risk:     goru.RiskRead,
		ExecuteFn: func(_ context.Context, args map[string]any) (string, error) {
			called = true
			return "echo:" + args["msg"].(string), nil
		},
	})

	trace, err := ag.RunTurn(t.Context(), "ext-sess", "say ping", nil, nil)
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	ctx := t.Context()
	if s, err := ag.EnsureSession(ctx, "ext-sess", ""); err != nil || s.ID != "ext-sess" {
		t.Fatal(s, err)
	}
	if !ag.Doctor().FilesEnabled || len(ag.MCPStatus()) != 0 {
		t.Fatal("unexpected diagnostics")
	}
	msgs, err := ag.ListMessages(ctx, "ext-sess")
	if err != nil || len(msgs) < 2 {
		t.Fatal(msgs, err)
	}
	if _, err := ag.Fork(ctx, "ext-sess", msgs[0].ID, "fork"); err != nil {
		t.Fatal(err)
	}
	if _, err := ag.Rewind(ctx, "ext-sess", msgs[0].ID); err != nil {
		t.Fatal(err)
	}
	sess, err := ag.CreateSession(ctx, "files")
	if err != nil {
		t.Fatal(err)
	}
	if sessions, err := ag.ListSessions(ctx, 10); err != nil || len(sessions) != 3 {
		t.Fatal(sessions, err)
	}
	item, err := ag.Upload(ctx, sess.ID, "sample.txt", []byte("sample"))
	if err != nil {
		t.Fatal(err)
	}
	if items, err := ag.ListArtifacts(ctx, sess.ID); err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
	if _, data, err := ag.GetArtifact(ctx, sess.ID, item.ID); err != nil || string(data) != "sample" {
		t.Fatal(err)
	}
	if _, _, err := ag.GetArtifact(ctx, "ext-sess", item.ID); err == nil {
		t.Fatal("foreign artifact")
	}
	if !called || trace.StopReason != "end_turn" || trace.Steps != 2 {
		t.Fatalf("unexpected result: called=%v trace=%+v", called, trace)
	}
}
`
	if err := os.WriteFile(filepath.Join(extDir, "consumer_test.go"), []byte(extTest), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(t.Context(), "go", "test", "-mod=mod", "-v", "./...")
	cmd.Dir = extDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("external module test failed: %v\n%s", err, string(out))
	}
}
