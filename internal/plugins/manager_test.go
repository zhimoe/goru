package plugins

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zhimoe/goru/internal/config"
	"github.com/zhimoe/goru/internal/tools"
)

func TestMoeJSPluginToolHookAndCommand(t *testing.T) {
	reg := tools.NewRegistry()
	mgr := NewManager(config.PluginsConfig{Enabled: true, MemoryLimitMB: 32, TimeoutSec: 5}, reg, "", false, nil)

	src := `
goru.registerTool({
  name: "hello_plugin",
  description: "Greets a user from MoeJS",
  riskLevel: "read",
  parameters: { type: "object", properties: { name: { type: "string" } } },
  execute: function(args) {
    return "Hello, " + (args.name || "world") + "!";
  }
});

goru.on("before_tool", function(ev) {
  if (ev.tool === "forbidden_tool") {
    return { block: true, reason: "blocked by policy plugin" };
  }
  return { block: false };
});

goru.registerCommand({
  name: "ping",
  description: "Responds pong",
  handler: function(arg) {
    return "pong:" + arg;
  }
});
`
	info := mgr.LoadSource("demo", "demo.js", src)
	if info.Error != "" {
		t.Fatalf("LoadSource error: %s", info.Error)
	}
	if len(info.Tools) != 1 || info.Tools[0] != "hello_plugin" {
		t.Fatalf("unexpected tools: %+v", info.Tools)
	}

	tool, ok := reg.Get("hello_plugin")
	if !ok {
		t.Fatalf("hello_plugin not registered")
	}
	out, err := tool.Execute(t.Context(), map[string]any{"name": "Goru"})
	if err != nil || out != "Hello, Goru!" {
		t.Fatalf("Execute: out=%q err=%v", out, err)
	}

	blocked, reason := mgr.RunHooks(t.Context(), "before_tool", map[string]any{"tool": "forbidden_tool"})
	if !blocked || reason != "blocked by policy plugin" {
		t.Fatalf("expected hook block, got blocked=%v reason=%q", blocked, reason)
	}

	cmd, ok := mgr.Command("ping")
	if !ok {
		t.Fatalf("ping command not registered")
	}
	cmdOut, err := cmd.Execute(t.Context(), "123")
	if err != nil || cmdOut != "pong:123" {
		t.Fatalf("Command.Execute: out=%q err=%v", cmdOut, err)
	}

	mgr.UnloadAll()
	if _, ok := reg.Get("hello_plugin"); ok {
		t.Fatalf("expected hello_plugin unregistered after UnloadAll")
	}
}

func TestReloadPreservesGuardsAndBuiltinTools(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GORU_CONFIG_DIR", dir)
	reg := tools.NewRegistry()
	builtin := &tools.FuncTool{ToolName: "write_file"}
	reg.Register(builtin)
	mgr := NewManager(config.PluginsConfig{Enabled: true}, reg, "", false, nil)
	if err := os.Mkdir(filepath.Join(dir, "plugins"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "plugins", "guard.js")
	load := func(src string, success bool) {
		t.Helper()
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		got := mgr.Reload()
		if len(got) != 1 || (got[0].Error == "") != success {
			t.Fatalf("reload: %+v", got)
		}
	}
	load(`goru.on("before_tool",function(){throw new Error("broken")});`, true)
	for _, source := range []string{`goru.on(`, `goru.registerTool({name:"extra"});goru.registerTool({name:"write_file"});`, `goru.registerTool({name:"test",riskLevel:"fake"});`} {
		load(source, false)
		if blocked, _ := mgr.RunHooks(t.Context(), "before_tool", map[string]any{}); !blocked {
			t.Fatal("guard lost")
		}
		if got, _ := reg.Get("write_file"); got != builtin {
			t.Fatal("builtin replaced")
		}
		if _, ok := reg.Get("extra"); ok {
			t.Fatal("partial registration")
		}
	}
	load(`goru.registerTool({name:"extra",execute:function(){return "v2"}});`, true)
	if _, ok := reg.Get("extra"); !ok {
		t.Fatal("fixed plugin unavailable")
	}
	if blocked, _ := mgr.RunHooks(t.Context(), "before_tool", map[string]any{}); blocked {
		t.Fatal("stale guard")
	}
}
