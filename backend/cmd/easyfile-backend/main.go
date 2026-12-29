package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/config"
	"github.com/jiri-one/easyfile/backend/internal/server"
	"golang.org/x/sys/unix"
)

const usage = `Usage: easyfile-backend COMMAND

  serve          run the backend; --listen lets paired devices in
  pair           show a one-time code for a new device
  devices        list the devices that are let in
  forget ID      stop letting a device in
  forget --all   let no device in and change the key of this machine
  version        show the version
`

func main() {
	if err := run(os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "easyfile-backend:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		args = []string{"help"}
	}
	command, args := args[0], args[1:]
	switch command {
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	case "version", "--version":
		fmt.Println(server.Version)
		return nil
	case "serve":
		return serve(args)
	case "pair":
		return pair(args)
	case "devices":
		return devices(args)
	case "forget":
		return forget(args)
	default:
		return fmt.Errorf("unknown command %q, see easyfile-backend help", command)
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
	limitMemory()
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

// limitMemory collects garbage earlier on a small server, where other services need the memory.
func limitMemory() {
	var system unix.Sysinfo_t
	if os.Getenv("GOMEMLIMIT") == "" && unix.Sysinfo(&system) == nil {
		debug.SetMemoryLimit(int64(system.Totalram) * int64(system.Unit) / 8)
	}
}

func listenArgs(args []string) []string {
	for i, arg := range args {
		if (arg == "--listen" || arg == "-listen") && (i+1 == len(args) || strings.HasPrefix(args[i+1], "-")) {
			args[i] = "--listen=:13279"
		}
	}
	return args
}
