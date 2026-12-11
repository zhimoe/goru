package codemode

import (
	"context"
	"strings"
	"testing"

	"github.com/zhimoe/goru/internal/tools"
)

func TestCodemodeChaining(t *testing.T) {
	reg := tools.NewRegistry()
	Register(reg, func(_ context.Context, toolName string, args map[string]any) (string, error) {
		if toolName == "echo" {
			return "echo:" + args["msg"].(string), nil
		}
		return "", nil
	}, 32)

	cm, ok := reg.Get("codemode")
	if !ok {
		t.Fatalf("codemode tool missing")
	}
	out, err := cm.Execute(t.Context(), map[string]any{
		"code": `
			const a = callTool("echo", { msg: "one" });
			const b = callTool("echo", { msg: "two" });
			print(a, b);
			return { combined: a + "+" + b };
		`,
	})
	if err != nil {
		t.Fatalf("codemode Execute: %v", err)
	}
	if !strings.Contains(out, "echo:one echo:two") || !strings.Contains(out, "echo:one+echo:two") {
		t.Fatalf("unexpected codemode output: %q", out)
	}
}
