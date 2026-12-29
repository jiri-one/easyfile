package sftp

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
	sftp "github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func serve(t *testing.T, dir string, extra ...ssh.Signer) (string, string) {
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
	for _, k := range extra {
		cfg.AddHostKey(k)
	}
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
	if err := f.Put(ctx, dir+"/bad", iotest.ErrReader(&files.Error{Code: files.Internal, Err: syscall.EIO}), files.PutOptions{Size: 1}); files.CodeOf(err) != files.Internal || !errors.Is(err, syscall.EIO) {
		t.Fatal("source error", err)
	}

	stage := strings.Repeat("b", 32)
	if err := os.WriteFile(dir+"/.small."+stage+".part", []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := f.Put(ctx, dir+"/small", strings.NewReader("new"), files.PutOptions{Size: 3, Stage: stage}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(dir + "/small"); err != nil || string(b) != "new" {
		t.Fatal(string(b), err)
	}
	if _, err := os.Stat(dir + "/.small." + stage + ".part"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stale upload", err)
	}
	if err := os.Remove(dir + "/small"); err != nil {
		t.Fatal(err)
	}

	p := dir + "/data"
	o := files.PutOptions{Size: 6, Part: "x"}
	if err = f.Put(ctx, p, strings.NewReader("abc"), o); err == nil {
		t.Fatal("short write")
	}
	if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("published short file")
	}
	if offset, err := f.Partial(ctx, p, o.Part); err != nil || offset != 0 {
		t.Fatal(offset, err)
	}
	if err = f.Put(ctx, p, strings.NewReader("abcdef"), o); err != nil {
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
	if _, err := f.readDir(ctx, dir, 1, 32<<20); files.CodeOf(err) != files.Invalid {
		t.Error("SFTP listing count limit", err)
	}
	if _, err := f.readDir(ctx, dir, 100, 8); files.CodeOf(err) != files.Invalid {
		t.Error("SFTP listing size limit", err)
	}
	if l, err := f.List(ctx, dir); err != nil || len(l) != 2 {
		t.Fatal(l, err)
	}
	if err = f.Mkdir(ctx, dir+"/private", 0700); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(dir + "/private"); err != nil || info.Mode().Perm() != 0700 {
		t.Fatal(info.Mode(), err)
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

func TestKnownAlgorithmAndPartialWindow(t *testing.T) {
	dir := t.TempDir()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	addr, _ := serve(t, dir, signer)
	cfg := Config{Home: t.TempDir()}
	if err = os.Mkdir(cfg.Home+"/.ssh", 0700); err != nil {
		t.Fatal(err)
	}
	line := knownhosts.Line([]string{addr}, signer.PublicKey()) + "\n"
	if err = os.WriteFile(cfg.Home+"/.ssh/known_hosts", []byte(line), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	conn := api.Connection{Address: addr, User: "test"}
	f, err := cfg.Dial(ctx, conn, api.Connect{Password: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	data := bytes.Repeat([]byte("easyfile"), 3*window/8)
	partial := bytes.Clone(data)
	clear(partial[window : window+32768])
	if err = os.WriteFile(dir+"/.upload.id.part", partial, 0600); err != nil {
		t.Fatal(err)
	}
	p := dir + "/upload"
	start, err := f.Partial(ctx, p, "id")
	if err != nil || start != window {
		t.Fatal(start, err)
	}
	options := files.PutOptions{Size: int64(len(data)), Part: "id", Offset: start}
	if err = f.Put(ctx, p, bytes.NewReader(data[start:]), options); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(p); err != nil || !bytes.Equal(got, data) {
		t.Fatal("incomplete resumed batch", err)
	}
	r, err := f.Open(ctx, p, 7)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	// A buffer smaller than a packet starts reading ahead.
	var got bytes.Buffer
	if _, err := io.CopyBuffer(&got, struct{ io.Reader }{r}, make([]byte, 9000)); err != nil || !bytes.Equal(got.Bytes(), data[7:]) {
		t.Fatal("wrong contents", got.Len(), err)
	}
	block, err := f.Open(ctx, p, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer block.Close()
	if _, err := io.CopyN(io.Discard, block, 64<<10); err != nil {
		t.Fatal(err)
	}
	if r := block.(*reader); r.ahead != nil || r.buffer.Buffered() != 0 {
		t.Fatal("a viewer waits for more than its block")
	}
}

func TestLocalReadError(t *testing.T) {
	err := wrap("/file", &os.PathError{Op: "read", Path: "/file", Err: syscall.EIO})
	if files.CodeOf(err) != files.Internal || !errors.Is(err, syscall.EIO) {
		t.Fatal(err)
	}
	err = wrap("/file", &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET})
	if files.CodeOf(err) != files.Offline {
		t.Fatal(err)
	}
}

type keepaliveServer struct {
	ssh.Conn
	checks int
	done   chan struct{}
}

func (s *keepaliveServer) Wait() error {
	<-s.done
	return nil
}

func (s *keepaliveServer) SendRequest(name string, reply bool, data []byte) (bool, []byte, error) {
	if name == "keepalive@openssh.com" && reply {
		s.checks++
	}
	return false, nil, nil
}

func TestKeepaliveEndsWithSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn, other := net.Pipe()
		defer conn.Close()
		defer other.Close()
		server := &keepaliveServer{done: make(chan struct{})}
		f := &FS{ssh: &ssh.Client{Conn: server}, conn: remote.Bound(conn)}
		go f.keepAlive()
		time.Sleep(31 * time.Second)
		synctest.Wait()
		if server.checks != 2 {
			t.Error("keepalives during slow operation", server.checks)
		}
		close(server.done)
		time.Sleep(time.Minute)
		synctest.Wait()
		if server.checks != 2 {
			t.Error("keepalives after close", server.checks)
		}
	})
}
