package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/config"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/peer"
)

func pair(args []string) error {
	socket, _, err := parse("pair", args, 0)
	if err != nil {
		return err
	}
	var p api.Pairing
	err = ask(socket, "POST", "pairing", &p)
	if files.CodeOf(err) == files.Offline {
		return errors.New("the backend runs without --listen, so no device can reach it")
	}
	if err != nil {
		return err
	}
	fmt.Printf("Code: %s (until %s)\n", p.Code, time.Unix(0, p.Expires).Format("15:04"))
	fmt.Println("Address:", strings.Join(p.Addresses, " or "))
	return nil
}

func devices(args []string) error {
	socket, _, err := parse("devices", args, 0)
	if err != nil {
		return err
	}
	var devices []api.Device
	if err := ask(socket, "GET", "devices", &devices); err != nil {
		return err
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	for _, d := range devices {
		fmt.Fprintf(w, "%s\t%q\tlast seen %s\n", d.ID, d.Name, time.Unix(0, d.Seen).Format("2006-01-02 15:04"))
	}
	return w.Flush()
}

func forget(args []string) error {
	socket, rest, err := parse("forget", args, 1)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return ask(socket, "DELETE", "devices", nil)
	}
	if !peer.ValidKey(rest[0]) {
		return errors.New("invalid device id, see easyfile-backend devices")
	}
	return ask(socket, "DELETE", "devices/"+rest[0], nil)
}

func parse(command string, args []string, want int) (socket string, rest []string, err error) {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.StringVar(&socket, "socket", config.Default().Socket, "Unix socket path")
	var all bool
	if command == "forget" {
		flags.BoolVar(&all, "all", false, "forget all devices and generate a new machine key")
	}
	if err = flags.Parse(args); err != nil {
		return "", nil, err
	}
	if all {
		want = 0
	}
	if flags.NArg() != want {
		return "", nil, fmt.Errorf("wrong number of arguments, see easyfile-backend help")
	}
	return socket, flags.Args(), nil
}

func ask(socket, method, path string, result any) error {
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	req, err := http.NewRequest(method, "http://localhost/v1/"+path, nil)
	if err != nil {
		return err
	}
	res, err := (&http.Client{Transport: transport, Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return fmt.Errorf("the backend does not run: %w", errors.Unwrap(err))
	}
	defer res.Body.Close()
	body := json.NewDecoder(res.Body)
	if res.StatusCode >= 300 {
		var failure struct{ Error api.Error }
		if err := body.Decode(&failure); err != nil {
			return errors.New(res.Status)
		}
		return &files.Error{Code: failure.Error.Code, Err: errors.New(failure.Error.Message)}
	}
	if result == nil {
		return nil
	}
	return body.Decode(result)
}
