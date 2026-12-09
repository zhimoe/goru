package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"

	"github.com/zhimoe/aglet/internal/config"
	mcpmanager "github.com/zhimoe/aglet/internal/mcp"
	"github.com/zhimoe/aglet/internal/permissions"
)

const mcpUsage = "usage: aglet mcp list|resources SERVER|read SERVER URI|prompts SERVER|prompt SERVER NAME [KEY=VALUE ...]"

func mcpCmd(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, mcpUsage)
		return 2
	}
	verb := args[0]
	var minArgs, maxArgs int
	switch verb {
	case "list":
	case "resources", "prompts":
		minArgs, maxArgs = 1, 1
	case "read":
		minArgs, maxArgs = 2, 2
	case "prompt":
		minArgs, maxArgs = 2, len(args)
	case "help", "-h", "--help":
		fmt.Fprintln(os.Stderr, mcpUsage)
		return 0
	default:
		fmt.Fprintln(os.Stderr, mcpUsage)
		return 2
	}
	fs := flag.NewFlagSet("mcp "+verb, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var cf commonFlags
	cf.register(fs)
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	pos := fs.Args()
	if len(pos) < minArgs || len(pos) > maxArgs {
		fmt.Fprintln(os.Stderr, mcpUsage)
		return 2
	}
	cfg, err := loadConfig(&cf)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		return 2
	}
	servers := cfg.MCPServers
	if len(pos) > 0 {
		server, ok := servers[pos[0]]
		if !ok || !server.IsEnabled() {
			fmt.Fprintf(os.Stderr, "MCP server %q is unavailable\n", pos[0])
			return 2
		}
		servers = map[string]config.MCPServerConfig{pos[0]: server}
	}
	logger, closeLog, err := cf.logger(os.Stderr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "log: %v\n", err)
		return 1
	}
	defer closeLog()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	policy := permissions.NewPolicy(cfg.Permissions)
	mgr, err := mcpmanager.New(ctx, servers, policy, nil, cfg.StrictMCP || len(pos) > 0, logger)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mcp: %v\n", err)
		return 1
	}
	defer mgr.Close()
	if err := runMCPAction(ctx, mgr, verb, pos); err != nil {
		fmt.Fprintf(os.Stderr, "mcp %s: %v\n", verb, err)
		return 1
	}
	return 0
}

func runMCPAction(ctx context.Context, mgr *mcpmanager.Manager, verb string, args []string) error {
	var value any
	var err error
	switch verb {
	case "list":
		tools := mgr.Tools()
		if len(tools) == 0 {
			fmt.Println("no MCP tools discovered (check mcp_servers in config)")
		}
		for _, t := range tools {
			fmt.Printf("%s\t%s\n", t.Name(), t.Description())
		}
		return nil
	case "resources":
		value, err = mgr.Resources(ctx, args[0])
	case "read":
		value, err = mgr.ReadResource(ctx, args[0], args[1])
	case "prompts":
		value, err = mgr.Prompts(ctx, args[0])
	case "prompt":
		params := make(map[string]string)
		for _, arg := range args[2:] {
			key, value, ok := strings.Cut(arg, "=")
			if !ok || key == "" {
				return fmt.Errorf("prompt arguments must use KEY=VALUE")
			}
			params[key] = value
		}
		value, err = mgr.GetPrompt(ctx, args[0], args[1], params)
	}
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(value)
}
