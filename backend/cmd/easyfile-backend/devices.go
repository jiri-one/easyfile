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
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/config"
)

func devices(command string, args []string) error {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	socket := flags.String("socket", config.Default().Socket, "Unix socket path")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected argument")
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", *socket)
	}}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, Timeout: 10 * time.Second}
	method, endpoint := "GET", "devices"
	if command == "pair" {
		method, endpoint = "POST", "pairing"
	}
	req, err := http.NewRequest(method, "http://localhost/v1/"+endpoint, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s failed (%s)", command, res.Status)
	}
	d := json.NewDecoder(res.Body)
	if command == "pair" {
		var p api.Pairing
		if err := d.Decode(&p); err != nil {
			return err
		}
		fmt.Fprintln(os.Stdout, p.Code)
		for _, addr := range p.Addresses {
			fmt.Println(addr)
		}
	} else {
		var devices []api.Device
		if err := d.Decode(&devices); err != nil {
			return err
		}
		for _, d := range devices {
			fmt.Printf("%q\t%s\t%s\n", strings.TrimSpace(d.Name), d.Key, time.Unix(0, d.Seen).Format(time.RFC3339))
		}
	}
	return nil
}

func listenArgs(args []string) []string {
	for i, arg := range args {
		if (arg == "--listen" || arg == "-listen") && (i+1 == len(args) || strings.HasPrefix(args[i+1], "-")) {
			args[i] = "--listen=:13279"
		}
	}
	return args
}
