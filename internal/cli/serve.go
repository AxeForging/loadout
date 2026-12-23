package cli

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/AxeForging/loadout/internal/web"
	"github.com/urfave/cli/v3"
)

func serveCmd() *cli.Command {
	return &cli.Command{
		Name:  "serve",
		Usage: "Serve the local web UI (dashboard, store browser, builder) on localhost",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:    "addr",
				Usage:   "Listen address (nothing is encrypted on the way: keep it on 127.0.0.1)",
				Value:   "127.0.0.1:4600",
				Sources: cli.EnvVars("LOADOUT_ADDR"),
			},
			&cli.BoolFlag{
				Name:  "dev",
				Usage: "Also accept requests from pages on other localhost ports (Vite dev server)",
			},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			eng, mgr, err := newEngineAndSources(cmd)
			if err != nil {
				return err
			}
			srv := web.New(web.Options{Addr: cmd.String("addr"), Engine: eng, Sources: mgr, Dev: cmd.Bool("dev")})
			ln, err := srv.Listen()
			if err != nil {
				return err
			}
			url, local := web.URL(ln.Addr())
			if !local {
				warn("warning: %s is reachable from other machines, and nothing is encrypted on the way: whoever gets hold of the address below, or can listen in on the network, can read and change your store and sync it into your agents. Use a 127.0.0.1 address unless you trust the whole network.\n", ln.Addr())
			}
			say("loadout web UI: %s\n", srv.OpenURL(url))
			if cmd.Bool("dev") {
				say("with 'pnpm dev': %s\n", srv.OpenURL("http://localhost:5173"))
			}
			say("The address is new every time and lets anyone who has it in: don't share it.\n")
			ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
			defer stop()
			return srv.Serve(ctx, ln)
		},
	}
}
