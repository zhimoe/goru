package browser

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"github.com/zhimoe/goru/internal/sandbox"
	"github.com/zhimoe/goru/internal/workspace"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"uuid"

	"github.com/zhimoe/goru/internal/config"
	"github.com/zhimoe/goru/internal/proc"
	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/tools"
	"github.com/zhimoe/goru/internal/tools/web"
)

// Available checks whether the configured agent-browser binary is on PATH.
func Available(binary string) (string, bool) {
	bin := cmp.Or(strings.TrimSpace(binary), "agent-browser")
	p, err := exec.LookPath(bin)
	return p, err == nil
}

// Register registers the `browser` tool powered by Vercel's `agent-browser` CLI.
func Register(reg *tools.Registry, cfg config.WebToolsConfig, ws string, allowPrivate bool, sessionID func(context.Context) string, sb *sandbox.Sandbox) {
	if !cfg.BrowserEnabled {
		return
	}
	bin := cmp.Or(strings.TrimSpace(cfg.BrowserBinary), "agent-browser")
	namespace := uuid.New().String()

	reg.MustRegister(&tools.FuncTool{
		ToolName: "browser",
		ToolDesc: "Automate a headless browser via `agent-browser` (snapshot + @e1 refs loop). Actions: open, snapshot, click, fill, type, press, screenshot, get_text, eval, wait, back, reload, close.",
		ToolParams: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type": "string",
					"enum": []string{"open", "snapshot", "click", "fill", "type", "press", "screenshot", "get_text", "eval", "wait", "back", "reload", "close"},
				},
				"url":     map[string]any{"type": "string", "description": "Target URL (for action=open)"},
				"ref":     map[string]any{"type": "string", "description": "Element ref like @e1 or CSS selector (for click/fill/type/get_text)"},
				"value":   map[string]any{"type": "string", "description": "Text, key, JS expression, file path, or wait ms"},
				"session": map[string]any{"type": "string", "description": "Optional browser label within the current Goru session"},
				"full":    map[string]any{"type": "boolean", "description": "Full page screenshot or full snapshot"},
			},
			"required": []string{"action"},
		},
		Risk:      protocol.RiskExec,
		Parallel:  false,
		IsTainted: true,
		ExecuteFn: func(ctx context.Context, args map[string]any) (string, error) {
			binPath, ok := Available(bin)
			if !ok {
				return "", fmt.Errorf("agent-browser binary %q not found on PATH. Install with: npm install -g agent-browser && agent-browser install", bin)
			}

			action, _ := args["action"].(string)
			urlStr, _ := args["url"].(string)
			ref, _ := args["ref"].(string)
			val, _ := args["value"].(string)
			sess, _ := args["session"].(string)
			full, _ := args["full"].(bool)
			if strings.HasPrefix(ref, "-") || strings.HasPrefix(val, "--") || val == "-p" {
				return "", fmt.Errorf("browser ref and value cannot supply command options")
			}

			sid := sessionID(ctx)
			if sid == "" {
				return "", fmt.Errorf("browser requires an active Goru session")
			}
			cmdArgs := []string{"--session", browserSessionName(namespace, sid, sess)}
			if cfg.BrowserProvider != "" {
				cmdArgs = append(cmdArgs, "-p", cfg.BrowserProvider)
			}

			if !allowPrivate && !cfg.BrowserEgressIsolated && action != "close" {
				return "", fmt.Errorf("browser requires externally enforced network isolation (web.browser_egress_isolated) or explicit allow_private_net")
			}
			var screenshot, tmp string
			switch action {
			case "open":
				if _, err := web.ValidateURL(urlStr, allowPrivate); err != nil {
					return "", err
				}
				cmdArgs = append(cmdArgs, "open", urlStr)
			case "snapshot":
				cmdArgs = append(cmdArgs, "snapshot")
				if !full {
					cmdArgs = append(cmdArgs, "-i")
				}
			case "click":
				if ref == "" {
					return "", fmt.Errorf("ref is required for click")
				}
				cmdArgs = append(cmdArgs, "click", ref)
			case "fill":
				if ref == "" {
					return "", fmt.Errorf("ref is required for fill")
				}
				cmdArgs = append(cmdArgs, "fill", ref, val)
			case "type":
				if ref == "" {
					return "", fmt.Errorf("ref is required for type")
				}
				cmdArgs = append(cmdArgs, "type", ref, val)
			case "press":
				cmdArgs = append(cmdArgs, "press", cmp.Or(val, "Enter"))
			case "screenshot":
				if val == "" {
					val = "screenshot-" + uuid.New().String() + ".png"
				}
				if !filepath.IsLocal(val) || strings.Contains(val, "..") || !strings.EqualFold(filepath.Ext(val), ".png") {
					return "", fmt.Errorf("expected a local .png path")
				}
				screenshot = val
				dir, err := os.MkdirTemp(ws, ".goru-screen-")
				if err != nil {
					return "", err
				}
				defer os.RemoveAll(dir)
				tmp = filepath.Join(dir, "capture.png")
				cmdArgs = append(cmdArgs, "screenshot", tmp)
				if full {
					cmdArgs = append(cmdArgs, "--full")
				}
			case "get_text":
				cmdArgs = append(cmdArgs, "get", "text", cmp.Or(ref, "body"))
			case "eval":
				if val == "" {
					return "", fmt.Errorf("value (JS expression) is required for eval")
				}
				cmdArgs = append(cmdArgs, "eval", val)
			case "wait":
				cmdArgs = append(cmdArgs, "wait", cmp.Or(val, "1000"))
			case "back":
				cmdArgs = append(cmdArgs, "back")
			case "reload":
				cmdArgs = append(cmdArgs, "reload")
			case "close":
				cmdArgs = append(cmdArgs, "close")
			default:
				return "", fmt.Errorf("unsupported browser action %q", action)
			}

			runCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
			defer cancel()
			cmd, err := sb.Command(runCtx, binPath, cmdArgs...)
			if err != nil {
				return "", err
			}
			cmd.Dir = ws
			proc.ConfigureGroup(cmd)
			buf := proc.NewBoundedBuffer(0)
			cmd.Stdout = buf
			cmd.Stderr = buf
			err = cmd.Run()
			out := buf.String()
			if err != nil {
				return "", fmt.Errorf("agent-browser %s failed: %v\n%s", action, err, string(out))
			}
			if screenshot != "" {
				root, err := os.OpenRoot(ws)
				if err != nil {
					return "", err
				}
				defer root.Close()
				rel, err := workspace.Relative(ws, tmp)
				if err != nil {
					return "", err
				}
				img, err := workspace.Read(root, rel)
				if err != nil {
					return "", err
				}
				if !img.Exists {
					return "", fmt.Errorf("browser produced no screenshot")
				}
				f, err := root.OpenFile(screenshot, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
				if err != nil {
					return "", err
				}
				_, err = f.Write(img.Data)
				closeErr := f.Close()
				if err != nil {
					return "", err
				}
				return screenshot, closeErr
			}
			return strings.TrimSpace(out), nil
		},
	})
}

func browserSessionName(runtimeID, sessionID, label string) string {
	key := fmt.Sprintf("%q/%q/%q", runtimeID, sessionID, label)
	hash := sha256.Sum256([]byte(key))
	return "goru-" + hex.EncodeToString(hash[:16])
}
