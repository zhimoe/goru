package mcp

import (
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/zhimoe/goru/internal/config"
	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/security"
	"github.com/zhimoe/goru/internal/tools"
)

func TestClassifyToolRiskAndReadOnlyGate(t *testing.T) {
	cases := []struct {
		name            string
		tool            *mcpsdk.Tool
		requireConfirm  bool
		wantRisk        string
		wantReadOnlyOK  bool
		wantAskDecision security.Decision
	}{
		{
			name:            "unknown_nil_annotations_no_confirm",
			tool:            &mcpsdk.Tool{Name: "mystery"},
			requireConfirm:  false,
			wantRisk:        protocol.RiskExec,
			wantReadOnlyOK:  false,
			wantAskDecision: security.DecisionAsk,
		},
		{
			name:            "unknown_nil_annotations_require_confirm",
			tool:            &mcpsdk.Tool{Name: "mystery"},
			requireConfirm:  true,
			wantRisk:        protocol.RiskExec,
			wantReadOnlyOK:  false,
			wantAskDecision: security.DecisionAsk,
		},
		{
			name: "readonly_annotated_no_confirm",
			tool: &mcpsdk.Tool{
				Name:        "search",
				Annotations: &mcpsdk.ToolAnnotations{ReadOnlyHint: true},
			},
			requireConfirm:  false,
			wantRisk:        protocol.RiskRead,
			wantReadOnlyOK:  true,
			wantAskDecision: security.DecisionAllow,
		},
		{
			name: "additive_write_no_confirm",
			tool: &mcpsdk.Tool{
				Name:        "create_note",
				Annotations: &mcpsdk.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: new(false)},
			},
			requireConfirm:  false,
			wantRisk:        protocol.RiskWrite,
			wantReadOnlyOK:  false,
			wantAskDecision: security.DecisionAsk,
		},
		{
			name: "destructive_require_confirm",
			tool: &mcpsdk.Tool{
				Name:        "drop_table",
				Annotations: &mcpsdk.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: new(true)},
			},
			requireConfirm:  true,
			wantRisk:        protocol.RiskExec,
			wantReadOnlyOK:  false,
			wantAskDecision: security.DecisionAsk,
		},
	}

	roPolicy := security.NewPolicyEngine(t.TempDir(), config.PermissionsConfig{Mode: "read-only"})
	askPolicy := security.NewPolicyEngine(t.TempDir(), config.PermissionsConfig{Mode: "ask"})

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotRisk := ClassifyToolRisk(tc.tool)
			if gotRisk != tc.wantRisk {
				t.Fatalf("ClassifyToolRisk = %q, want %q", gotRisk, tc.wantRisk)
			}
			if gotRO := security.IsReadOnlyAllowed(gotRisk); gotRO != tc.wantReadOnlyOK {
				t.Fatalf("IsReadOnlyAllowed(%q) = %v, want %v", gotRisk, gotRO, tc.wantReadOnlyOK)
			}
			roDec, _ := roPolicy.Evaluate("s1", "mcp__srv__"+tc.tool.Name, gotRisk, nil)
			if tc.wantReadOnlyOK && roDec != security.DecisionAllow {
				t.Fatalf("read-only policy expected allow, got %s", roDec)
			}
			if !tc.wantReadOnlyOK && roDec != security.DecisionDeny {
				t.Fatalf("read-only policy expected deny for risk=%s (requireConfirm=%v), got %s", gotRisk, tc.requireConfirm, roDec)
			}
			askDec, _ := askPolicy.Evaluate("s1", "mcp__srv__"+tc.tool.Name, gotRisk, nil)
			if askDec != tc.wantAskDecision {
				t.Fatalf("ask policy = %s, want %s", askDec, tc.wantAskDecision)
			}
		})
	}
}

func TestMCPApplicationFailureIsNotSuccess(t *testing.T) {
	r := &mcpsdk.CallToolResult{IsError: true, Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: "invalid amount"}}}
	if _, err := renderCallResult(r); err == nil || err.Error() != "MCP tool failed: invalid amount" {
		t.Fatal(err)
	}
}

func TestImageAndReload(t *testing.T) {
	s, err := renderCallResult(&mcpsdk.CallToolResult{Content: []mcpsdk.Content{&mcpsdk.ImageContent{MIMEType: "image/png", Data: []byte("abc")}}})
	if err != nil || s != "" {
		t.Error("base64 text", s, err)
	}
	reg := tools.NewRegistry()
	old := &tools.FuncTool{ToolName: "old"}
	reg.Register(old)
	m := NewManager(reg, nil, map[string]config.MCPServerConfig{"bad": {Enabled: true, Command: "missing-goru-test-binary"}})
	m.servers["old"] = &managedServer{tools: []*tools.FuncTool{old}}
	m.Reload(t.Context())
	if _, ok := reg.Get("old"); !ok {
		t.Error("lost working tool")
	}
}
