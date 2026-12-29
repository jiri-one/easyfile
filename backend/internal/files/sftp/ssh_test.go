package sftp

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	sftp "github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func serve(t *testing.T, dir string) (string, string) {
	t.Helper()
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(key)
	cfg := &ssh.ServerConfig{PasswordCallback: func(c ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		if c.User() == "test" && string(p) == "test" {
			return nil, nil
		}
		return nil, errors.New("bad login")
	}}
	cfg.AddHostKey(signer)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			wg.Go(func() {
				defer conn.Close()
				_, ch, req, err := ssh.NewServerConn(conn, cfg)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(req)
				for channel := range ch {
					c, requests, err := channel.Accept()
					if err != nil {
						return
					}
					for req := range requests {
						if req.Type != "subsystem" {
							req.Reply(false, nil)
							continue
						}
						req.Reply(true, nil)
						s, err := sftp.NewServer(c, sftp.WithServerWorkingDirectory(dir))
						if err != nil {
							t.Error(err)
							return
						}
						s.Serve()
						s.Close()
						return
					}
				}
			})
		}
	})
	t.Cleanup(func() { l.Close(); wg.Wait() })
	return l.Addr().String(), ssh.FingerprintSHA256(signer.PublicKey())
}

func TestSSH(t *testing.T) {
	dir := t.TempDir()
	addr, key := serve(t, dir)
	_, port, _ := net.SplitHostPort(addr)
	cfg := Config{Home: t.TempDir()}
	if err := os.Mkdir(cfg.Home+"/.ssh", 0700); err != nil {
		t.Fatal(err)
	}
	config := fmt.Sprintf(
		"Host phone\n HostName 127.0.0.1\n Port %s\n User test\n IdentityFile ~/key\n"+
			"Host *\n User fallback\n", port)
	if err := os.WriteFile(cfg.Home+"/.ssh/config", []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	hosts, err := cfg.Hosts()
	if err != nil || len(hosts) != 1 || hosts[0].Address != addr ||
		hosts[0].User != "test" || hosts[0].KeyFile != cfg.Home+"/key" {
		t.Fatal(hosts, err)
	}
	ctx := t.Context()
	conn := api.Connection{Address: "phone"}
	_, err = cfg.Dial(ctx, conn, api.Connect{})
	if files.CodeOf(err) != files.UnknownHost || err.Error() != key {
		t.Fatal(err)
	}
	if _, err := cfg.Dial(ctx, conn, api.Connect{HostKey: key}); files.CodeOf(err) != files.NeedsPassword {
		t.Fatal(err)
	}
	f, err := cfg.Dial(ctx, conn, api.Connect{Password: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	p := dir + "/data"
	o := files.PutOptions{Size: 6, Part: "x"}
	if err = f.Put(ctx, p, strings.NewReader("abc"), o); err == nil {
		t.Fatal("short write")
	}
	if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("published short file")
	}
	o.Offset, err = f.Partial(ctx, p, o.Part)
	if err != nil || o.Offset != 3 {
		t.Fatal(o.Offset, err)
	}
	if err = f.Put(ctx, p, strings.NewReader("def"), o); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(p); err != nil || string(b) != "abcdef" {
		t.Fatal(string(b), err)
	}
	if err = f.Symlink(ctx, "data", dir+"/link"); err != nil {
		t.Fatal(err)
	}
	if d, err := f.Stat(ctx, dir+"/link"); err != nil || d.Entry.TargetKind != files.File {
		t.Fatal(d, err)
	}
	if l, err := f.List(ctx, dir); err != nil || len(l) != 2 {
		t.Fatal(l, err)
	}
	if err = f.Put(ctx, p, strings.NewReader("changed"), files.PutOptions{Size: 7, Replace: true}); err != nil {
		t.Fatal(err)
	}
	r, err := f.Open(ctx, p, 2)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	r.Close()
	if err != nil || string(b) != "anged" {
		t.Fatal(string(b), err)
	}
	f.Reconnect = func(ctx context.Context) (*FS, error) {
		next, err := cfg.Dial(ctx, conn, api.Connect{Password: "test"})
		if err == nil {
			t.Cleanup(func() { next.Close() })
		}
		return next, err
	}
	f.Close()
	f.Wait()
	if err = f.Remove(ctx, p); err != nil {
		t.Fatal(err)
	}
}
