package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"text/tabwriter"

	"github.com/zhimoe/aglet/internal/config"
	sessionstore "github.com/zhimoe/aglet/internal/session"
)

const sessionsUsage = "usage: aglet sessions list|export ID|fork ID [NEW_ID]|rename ID NAME|delete ID"

func sessionsCmd(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, sessionsUsage)
		return 2
	}
	verb := args[0]
	var minArgs, maxArgs int
	switch verb {
	case "list":
	case "export", "delete":
		minArgs, maxArgs = 1, 1
	case "fork":
		minArgs, maxArgs = 1, 2
	case "rename":
		minArgs, maxArgs = 2, 2
	case "help", "--help", "-h":
		fmt.Fprintln(os.Stderr, sessionsUsage)
		return 0
	default:
		fmt.Fprintln(os.Stderr, sessionsUsage)
		return 2
	}
	fs := flag.NewFlagSet("sessions "+verb, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var configPath string
	fs.StringVar(&configPath, "config", "", "config file path")
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	pos := fs.Args()
	if len(pos) < minArgs || len(pos) > maxArgs {
		fmt.Fprintln(os.Stderr, sessionsUsage)
		return 2
	}
	cfg, _, err := config.Load(configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		return 2
	}
	store, err := sessionstore.Open(cfg.SessionDB, config.AppName, "local")
	if err != nil {
		fmt.Fprintf(os.Stderr, "sessions: %v\n", err)
		return 1
	}
	defer store.Close()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if err := runSessionsAction(ctx, store, os.Stdout, verb, pos); err != nil {
		fmt.Fprintf(os.Stderr, "sessions %s: %v\n", verb, err)
		return 1
	}
	return 0
}

func runSessionsAction(ctx context.Context, store *sessionstore.Store, out io.Writer, verb string, args []string) error {
	switch verb {
	case "list":
		infos, err := store.List(ctx)
		if err != nil {
			return err
		}
		if len(infos) == 0 {
			_, err = fmt.Fprintln(out, "no sessions")
			return err
		}
		tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tNAME\tUPDATED\tEVENTS\tPREVIEW")
		for i := len(infos) - 1; i >= 0; i-- {
			in := infos[i]
			fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\n", in.ID, strings.Join(strings.Fields(in.Name), " "),
				in.UpdatedAt.Format("2006-01-02 15:04"), in.Events, in.Preview)
		}
		return tw.Flush()
	case "export":
		data, err := store.Export(ctx, args[0])
		if err != nil {
			return err
		}
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(data)
	case "fork":
		var newID string
		if len(args) == 2 {
			newID = args[1]
		}
		id, err := store.Fork(ctx, args[0], newID)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, id)
		return err
	case "rename":
		return store.Rename(ctx, args[0], args[1])
	case "delete":
		return store.Delete(ctx, args[0])
	default:
		return fmt.Errorf("unknown session command %q", verb)
	}
}
