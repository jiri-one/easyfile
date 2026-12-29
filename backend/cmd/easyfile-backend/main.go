package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/config"
	"github.com/jiri-one/easyfile/backend/internal/server"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		slog.Error("Backend stopped", "error", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("expected serve, pair, devices or version")
	}
	switch args[0] {
	case "version", "--version":
		fmt.Println(server.Version)
		return nil
	case "pair", "devices":
		return devices(args[0], args[1:])
	case "serve":
		return serve(args[1:])
	default:
		return errors.New("unknown command")
	}
}

func serve(args []string) error {
	dirs := config.Default()
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.StringVar(&dirs.Socket, "socket", dirs.Socket, "Unix socket path")
	flags.StringVar(&dirs.Config, "config", dirs.Config, "configuration directory")
	flags.StringVar(&dirs.State, "state", dirs.State, "state directory")
	listen := flags.String("listen", "", "allow paired devices on [address]:port (default :13279)")
	idle := flags.Bool("idle-exit", false, "exit after a minute without a client or work")
	if err := flags.Parse(listenArgs(args)); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected argument")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	s, err := server.New(dirs)
	if err != nil {
		return err
	}
	if *listen != "" {
		s.ListenOn(*listen)
	}
	var timeout time.Duration
	if *idle {
		timeout = time.Minute
	}
	return s.Serve(ctx, timeout)
}
