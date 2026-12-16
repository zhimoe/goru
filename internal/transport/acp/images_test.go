package acp

import (
	"bytes"
	"encoding/base64"
	"encoding/json/v2"
	"strings"
	"testing"

	"github.com/zhimoe/mote/internal/core/runtime"
	"github.com/zhimoe/mote/internal/protocol"
)

func TestInitializeAdvertisesImageCapability(t *testing.T) {
	var out bytes.Buffer
	NewServer(nil, nil, &out).handle(t.Context(), rpcFrame{ID: 1, Method: "initialize", Params: map[string]any{}})
	var resp struct {
		Result struct {
			AgentCapabilities struct {
				PromptCapabilities struct {
					Image bool `json:"image"`
				} `json:"promptCapabilities"`
			} `json:"agentCapabilities"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("decode initialize response: %v (%s)", err, out.String())
	}
	if !resp.Result.AgentCapabilities.PromptCapabilities.Image {
		t.Fatalf("initialize did not advertise image prompt capability: %s", out.String())
	}
}

func TestPromptWithImagesPassesAttachments(t *testing.T) {
	t.Setenv("MOTE_CONFIG_DIR", t.TempDir())
	t.Setenv("DEEPSEEK_API_KEY", "sk-acp-image-test")
	provider := &acpRecordingProvider{}
	rt, err := runtime.New(t.Context(), runtime.Options{
		Workspace: t.TempDir(), InMemoryStore: true, DisableMCP: true,
		ApprovalMode: "auto", CustomProvider: provider,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	sess, err := rt.NewSession(t.Context(), "acp-images")
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte("\x89PNG\r\n\x1a\nimage-payload")
	data := base64.StdEncoding.EncodeToString(raw)
	var out bytes.Buffer
	server := NewServer(rt, nil, &out)
	server.handle(t.Context(), rpcFrame{ID: 1, Method: "session/prompt", Params: map[string]any{
		"sessionId": sess.ID,
		"prompt": []any{
			map[string]any{"type": "text", "text": "describe this"},
			map[string]any{"type": "image", "data": data, "mimeType": "image/png"},
		},
	}})
	if strings.Contains(out.String(), `"error"`) {
		t.Fatalf("prompt returned error: %s", out.String())
	}
	if len(provider.requests) != 1 {
		t.Fatalf("provider requests = %d, want 1", len(provider.requests))
	}
	var user *protocol.Message
	for i := range provider.requests[0].Messages {
		if m := provider.requests[0].Messages[i]; m.Role == protocol.RoleUser {
			user = &m
		}
	}
	if user == nil || user.Content != "describe this" || len(user.Images) != 1 {
		t.Fatalf("user message = %+v", user)
	}
	if user.Images[0].MIMEType != "image/png" || user.Images[0].Data != data {
		t.Fatalf("image attachment = %+v", user.Images[0])
	}
}

func TestParseACPPromptRejectsInvalidBlocksWithoutLeakingData(t *testing.T) {
	valid := base64.StdEncoding.EncodeToString([]byte("secret-image-payload"))
	tooMany := make([]any, 5)
	for i := range tooMany {
		tooMany[i] = map[string]any{"type": "image", "data": valid, "mimeType": "image/png"}
	}
	cases := []struct {
		name   string
		prompt any
	}{
		{"invalid base64", []any{map[string]any{"type": "image", "data": "!!" + valid + "!!", "mimeType": "image/png"}}},
		{"non image mime", []any{map[string]any{"type": "image", "data": valid, "mimeType": "text/plain"}}},
		{"too many images", tooMany},
		{"unsupported block", []any{map[string]any{"type": "audio", "data": valid}}},
		{"empty prompt", []any{map[string]any{"type": "text", "text": "  "}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("MOTE_CONFIG_DIR", t.TempDir())
			t.Setenv("DEEPSEEK_API_KEY", "sk-acp-image-test")
			provider := &acpRecordingProvider{}
			rt, err := runtime.New(t.Context(), runtime.Options{
				Workspace: t.TempDir(), InMemoryStore: true, DisableMCP: true,
				ApprovalMode: "auto", CustomProvider: provider,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer rt.Close()
			sess, err := rt.NewSession(t.Context(), "acp-invalid")
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			NewServer(rt, nil, &out).handle(t.Context(), rpcFrame{ID: 1, Method: "session/prompt", Params: map[string]any{
				"sessionId": sess.ID, "prompt": tc.prompt,
			}})
			text := out.String()
			if !strings.Contains(text, `"error"`) || strings.Contains(text, `"result"`) {
				t.Fatalf("expected JSON-RPC error, got %s", text)
			}
			if strings.Contains(text, valid) {
				t.Fatalf("error response leaked image base64: %s", text)
			}
			if len(provider.requests) != 0 {
				t.Fatalf("provider called for invalid prompt: %d", len(provider.requests))
			}
		})
	}
}

func TestParseACPPromptSupportsSnakeCaseMIMEAndImageOnly(t *testing.T) {
	raw := []byte("\x89PNG\r\n\x1a\nimage")
	data := base64.StdEncoding.EncodeToString(raw)
	text, images, err := parseACPPrompt([]any{map[string]any{"type": "image", "data": data, "mime_type": "image/png"}})
	if err != nil || text != "" || len(images) != 1 || images[0].MIMEType != "image/png" {
		t.Fatalf("parse image-only prompt = %q, %+v, %v", text, images, err)
	}
}
