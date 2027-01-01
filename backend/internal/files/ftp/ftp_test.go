package ftp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http/httptest"
	"net/textproto"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/iotest"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
)

// control hangs up after an answer from last.
func control(t *testing.T, root *os.Root, conn net.Conn, cfg *tls.Config, last map[string]string) (quit bool) {
	defer conn.Close()
	send := func(s string) { fmt.Fprint(conn, s+"\r\n") }
	send("220 ready")
	var l net.Listener
	var from string
	var offset int64
	scan := bufio.NewScanner(conn)
	for scan.Scan() {
		cmd, arg, _ := strings.Cut(scan.Text(), " ")
		name := strings.TrimPrefix(arg, "/")
		if answer, ok := last[cmd]; ok {
			io.WriteString(conn, answer)
			conn.Close()
			return false
		}
		switch cmd {
		case "AUTH":
			if cfg == nil {
				send("502 unsupported")
				continue
			}
			send("234 start TLS")
			conn = tls.Server(conn, cfg)
			scan = bufio.NewScanner(conn)
		case "PBSZ", "PROT":
			send("200 ok")
		case "USER":
			if arg != "anonymous" {
				t.Error("expected anonymous login")
			}
			send("230 ok")
		case "TYPE":
			send("200 ok")
		case "PWD":
			send(`257 "/"`)
		case "EPSV":
			var err error
			l, err = net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Error(err)
				return false
			}
			send(fmt.Sprintf("229 (|||%d|)", l.Addr().(*net.TCPAddr).Port))
		case "FEAT":
			send("211-Features\r\n MDTM\r\n211 End")
		case "MDTM":
			if name == "old" {
				send("213 20030102070000")
			} else {
				send("550 missing")
			}
		case "SIZE":
			if name == "500" || name == "502" {
				send(name + " unsupported")
			} else if i, err := root.Stat(name); err == nil {
				send(fmt.Sprintf("213 %d", i.Size()))
			} else {
				send("550 missing")
			}
		case "REST":
			offset, _ = strconv.ParseInt(arg, 10, 64)
			send("350 continue")
		case "STOR", "RETR", "LIST":
			send("150 data")
			data, err := l.Accept()
			l.Close()
			if err != nil {
				t.Error(err)
				return false
			}
			if cmd == "LIST" && strings.TrimPrefix(arg, "-a ") == "/many" {
				io.WriteString(data, strings.Repeat("\n", (1<<18)+1))
			} else if cmd == "LIST" {
				all := strings.HasPrefix(arg, "-a")
				if all && arg != "-a /denied" {
					fmt.Fprint(data, "drwxr-xr-x 1 user group 0 Dec 10 12:00 .\r\n")
				}
				if arg == "-a /dates" {
					fmt.Fprint(data, "-rw-r--r-- 1 user group 0 Jan 02 2003 old\r\n-rw-r--r-- 1 user group 1 Dec 10 12:00 now\r\n")
				}
				list, _ := fs.ReadDir(root.FS(), ".")
				for _, e := range list {
					if e.Name() == ".invisible" || !all && strings.HasPrefix(e.Name(), ".") {
						continue
					}
					i, _ := e.Info()
					fmt.Fprintf(data, "-rw-r--r-- 1 user group %d Dec 10 12:00 %s\r\n", i.Size(), e.Name())
				}
			} else if cmd == "STOR" {
				f, err := root.OpenFile(name, os.O_CREATE|os.O_WRONLY, 0600)
				if err != nil {
					t.Error(err)
					return false
				}
				f.Seek(offset, io.SeekStart)
				io.Copy(f, data)
				f.Close()
			} else {
				f, err := root.Open(name)
				if err != nil {
					t.Error(err)
					return false
				}
				f.Seek(offset, io.SeekStart)
				io.Copy(data, f)
				f.Close()
			}
			offset = 0
			data.Close()
			send("226 ok")
		case "RNFR":
			from = name
			send("350 ok")
		case "RNTO":
			if err := root.Rename(from, name); err != nil {
				t.Error(err)
			}
			send("250 ok")
		case "DELE":
			root.Remove(name)
			send("250 ok")
		case "QUIT":
			return true
		default:
			send("502 unsupported")
		}
	}
	return false
}

func TestFTP(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			wg.Go(func() { control(t, root, c, nil, nil) })
		}
	})
	defer func() { l.Close(); wg.Wait() }()
	ctx := t.Context()
	addr := l.Addr().String()
	for _, tc := range []struct {
		address, key string
		code         files.Code
	}{
		{"ftps://" + addr, "", files.Unsupported},
		{addr, "previous", files.HostKeyChanged},
	} {
		_, _, err := Dial(ctx, api.Connection{Address: tc.address}, api.Connect{}, tc.key)
		if files.CodeOf(err) != tc.code {
			t.Fatal(err)
		}
	}
	f, _, err := Dial(ctx, api.Connection{Address: l.Addr().String()}, api.Connect{}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Put(ctx, "/bad", iotest.ErrReader(&files.Error{Code: files.Internal, Err: syscall.EIO}), files.PutOptions{Size: 1}); files.CodeOf(err) != files.Internal || !errors.Is(err, syscall.EIO) {
		t.Fatal("source error", err)
	}

	if _, err := f.List(ctx, "/denied"); files.CodeOf(err) != files.Denied {
		t.Fatal("incomplete listing", err)
	}
	dates, err := f.List(ctx, "/dates")
	if err != nil || len(dates) < 2 || time.Unix(0, dates[1].Modified).UTC().Hour() != 12 {
		t.Fatal("date without time", dates, err)
	}
	for _, name := range []string{".hidden", ".invisible"} {
		if err := root.WriteFile(name, []byte("old"), 0600); err != nil {
			t.Fatal(err)
		}
		list, err := f.List(ctx, "/")
		if err != nil || (len(list) == 1) != (name == ".hidden") {
			t.Fatal(name, list, err)
		}
		if err := f.Put(ctx, "/"+name, strings.NewReader("new"), files.PutOptions{Size: 3}); files.CodeOf(err) != files.Exists {
			t.Fatal(name, err)
		}
		if b, err := root.ReadFile(name); err != nil || string(b) != "old" {
			t.Fatal(name, string(b), err)
		}
		if err := root.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"500", "502"} {
		if err := f.Put(ctx, "/"+name, strings.NewReader("new"), files.PutOptions{Size: 3}); err != nil {
			t.Fatal("server without SIZE", err)
		}
		if err := root.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
	stage := strings.Repeat("b", 32)
	tmp := ".small." + stage + ".part"
	if err := root.WriteFile(tmp, []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := f.Put(ctx, "/small", strings.NewReader("new"), files.PutOptions{Size: 3, Stage: stage}); err != nil {
		t.Fatal(err)
	}
	if b, err := root.ReadFile("small"); err != nil || string(b) != "new" {
		t.Fatal(string(b), err)
	}
	if _, err := root.Stat(tmp); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stale upload", err)
	}
	if err := root.Remove("small"); err != nil {
		t.Fatal(err)
	}

	o := files.PutOptions{Part: "part", Size: 6}
	if err = f.Put(ctx, "/data", strings.NewReader("abc"), o); err == nil {
		t.Fatal("short write")
	}
	o.Offset, err = f.Partial(ctx, "/data", "part")
	if err != nil || o.Offset != 3 {
		t.Fatal(o.Offset, err)
	}
	if err = f.Put(ctx, "/data", strings.NewReader("def"), o); err != nil {
		t.Fatal(err)
	}
	list, err := f.List(ctx, "/")
	if err != nil || len(list) != 1 || list[0].Name != "data" || list[0].Size != 6 {
		t.Fatal(list, err)
	}
	r, err := f.Open(ctx, "/data", 2)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	r.Close()
	if err != nil || string(b) != "cdef" {
		t.Fatal(string(b), err)
	}
	if err = f.Put(ctx, "/data", strings.NewReader(""), files.PutOptions{}); files.CodeOf(err) != files.Exists {
		t.Fatal(err)
	}
	if _, err := f.List(ctx, "/many"); files.CodeOf(err) != files.Invalid {
		t.Error("listing line limit", err)
	}
	f.StateDir = t.TempDir() + "/state"
	t.Setenv("TMPDIR", t.TempDir()+"/missing")
	limited, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	original, err := f.Open(limited, "/data", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer original.Close()
	if err = f.Put(limited, "/copy", original, files.PutOptions{Size: 6}); err != nil {
		t.Fatal(err)
	}
	if b, err := root.ReadFile("copy"); err != nil || string(b) != "abcdef" {
		t.Fatal("same-server copy", err)
	}
	if err = f.Remove(ctx, "/data"); err != nil {
		t.Fatal(err)
	}
	t.Run("mounted ranges", func(t *testing.T) { testReadRange(t, f, root) })
}

func testReadRange(t *testing.T, f *FS, root *os.Root) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	const block, size = 512 << 10, 2 << 20
	data := map[string][]byte{
		"first":  bytes.Repeat([]byte("abcde"), size/5+1)[:size],
		"second": bytes.Repeat([]byte("12345"), size/5+1)[:size],
	}
	for name, content := range data {
		if err := root.WriteFile(name, content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	buf := make([]byte, block)
	for _, read := range []struct {
		name string
		off  int64
	}{
		{"first", 0}, {"second", 0}, {"first", block}, {"first", 2 * block},
		{"second", 123}, {"second", size - block}, {"first", 0},
	} {
		if err := f.ReadRange(ctx, "/"+read.name, buf, read.off, size); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(buf, data[read.name][read.off:read.off+block]) {
			t.Fatalf("%s differs at %d", read.name, read.off)
		}
	}
	if _, err := f.Stat(ctx, "/second"); err != nil {
		t.Fatal(err)
	}
	held, err := f.Open(ctx, "/first", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	wait, end := context.WithTimeout(ctx, 10*time.Millisecond)
	defer end()
	if err := f.ReadRange(wait, "/second", buf, 0, size); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("did not cancel waiting for the download slot", err)
	}
}

func TestAmbiguous550(t *testing.T) {
	for message, code := range map[string]files.Code{
		"No such file": files.NotFound, "Permission denied": files.Denied,
		"File exists": files.Exists, "Directory not empty": files.NotEmpty,
	} {
		if files.CodeOf(wrap("", &textproto.Error{Code: 550, Msg: message})) != code {
			t.Error(message)
		}
	}
}

func TestExplicitTLS(t *testing.T) {
	if addr := os.Getenv("EASYFILE_TEST_RENEWAL"); addr != "" {
		f, key, err := Dial(t.Context(), api.Connection{Address: addr}, api.Connect{}, "previous")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if key == "" || key == "previous" {
			t.Fatal("renewed certificate was not saved")
		}
		return
	}
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			wg.Go(func() { control(t, nil, c, server.TLS, nil) })
		}
	})
	defer func() { l.Close(); wg.Wait() }()
	ctx := t.Context()
	conn := api.Connection{Address: l.Addr().String()}
	_, _, err = Dial(ctx, conn, api.Connect{}, "")
	if files.CodeOf(err) != files.UnknownHost || !strings.HasPrefix(err.Error(), "SHA256:") {
		t.Fatal(err)
	}
	pin := err.Error()
	_, _, err = Dial(ctx, conn, api.Connect{HostKey: "other"}, "")
	if files.CodeOf(err) != files.UnknownHost || err.Error() != pin {
		t.Fatal(err)
	}
	f, saved, err := Dial(ctx, conn, api.Connect{HostKey: pin}, "")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if pin != saved {
		t.Fatal("did not save confirmed key")
	}
	conn.Address = "ftps://" + conn.Address
	f, _, err = Dial(ctx, conn, api.Connect{}, saved)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	_, _, err = Dial(ctx, conn, api.Connect{HostKey: pin}, "previous")
	if files.CodeOf(err) != files.HostKeyChanged {
		t.Fatal(err)
	}

	// The system root pool is initialized once per process.
	dir := t.TempDir()
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.WriteFile(dir+"/root.pem", cert, 0600); err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestExplicitTLS$")
	child.Env = append(os.Environ(), "EASYFILE_TEST_RENEWAL="+conn.Address,
		"SSL_CERT_FILE="+dir+"/root.pem", "SSL_CERT_DIR="+dir)
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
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

type unclosed struct{ net.Conn }

func (unclosed) Close() error { return nil }

func TestEndOfTheControlConnection(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	type end struct {
		quit bool
		err  error
	}
	ended := make(chan end, 2)
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				quit := control(t, nil, unclosed{conn}, nil, nil)
				conn.SetReadDeadline(time.Now().Add(5 * time.Second))
				_, err := conn.Read(make([]byte, 1))
				ended <- end{quit, err}
			}()
		}
	}()
	for _, busy := range []bool{false, true} {
		f, _, err := Dial(t.Context(), api.Connection{Address: l.Addr().String()}, api.Connect{}, "")
		if err != nil {
			t.Fatal(err)
		}
		// Only a reset makes the system drop what it has not sent yet, here after the attempt with TLS.
		if end := <-ended; !errors.Is(end.err, syscall.ECONNRESET) {
			t.Fatal(end)
		}
		if busy {
			c, err := f.acquire(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			f.Close()
			f.release(c, nil)
		} else {
			f.Close()
		}
		if end := <-ended; !end.quit || end.err != io.EOF {
			t.Fatal("a session in order has to say goodbye", busy, end)
		}
	}
}

func TestSessionThatEnded(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.WriteFile("file", nil, 0600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	dial := func(cfg *tls.Config, command, answer string) (*FS, error) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		go func() {
			for {
				conn, err := l.Accept()
				if err != nil {
					return
				}
				go control(t, root, conn, cfg, map[string]string{command: answer})
			}
		}()
		conn := api.Connection{Address: l.Addr().String()}
		f, _, err := Dial(t.Context(), conn, api.Connect{}, "")
		if files.CodeOf(err) == files.UnknownHost {
			f, _, err = Dial(t.Context(), conn, api.Connect{HostKey: err.Error()}, "")
		}
		return f, err
	}
	long := strings.Repeat("x", 1<<20)
	for _, tc := range []struct {
		cfg    *tls.Config
		answer string
		code   files.Code
	}{
		{nil, "", files.Offline},
		{nil, `257 "/wo`, files.Offline},
		{nil, `257 "/work"`, files.Offline},
		{nil, `257 "/"` + long, files.Invalid},
		{server.TLS, "", files.Offline},
		{server.TLS, "257 " + long, files.Invalid},
	} {
		if f, err := dial(tc.cfg, "PWD", tc.answer); f != nil || files.CodeOf(err) != tc.code {
			t.Error(tc.cfg != nil, len(tc.answer), f, err)
		}
	}
	for command, answer := range map[string]string{"DELE": "421 closing\r\n", "MDTM": ""} {
		f, err := dial(nil, command, answer)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := f.Remove(t.Context(), "/file"); files.CodeOf(err) != files.Offline {
			t.Error(command, err)
		}
		for range 2 {
			// A listing can do without the exact time, but the next one needs another session.
			if list, err := f.List(t.Context(), "/"); err != nil || len(list) != 1 {
				t.Error(command, list, err)
			}
		}
	}
}

func TestNoCommandAfterAnUnansweredOne(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()
	go io.Copy(io.Discard, server)
	client.SetReadDeadline(time.Now())
	c := &controlConn{Conn: client}
	if _, err := c.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal(err)
	}
	if _, err := c.Write([]byte("DELE file\r\n")); err == nil {
		t.Fatal("the connection still takes commands")
	}
	c.Read(make([]byte, 1))
	if err := *c.ended.Load(); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("forgot the first reason", err)
	}
}

func TestFTPControlLimit(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		io.WriteString(c, "220 "+strings.Repeat("x", 1<<20)+"\r\n")
	})
	defer func() { l.Close(); wg.Wait() }()
	_, _, err = Dial(t.Context(), api.Connection{Address: l.Addr().String()}, api.Connect{}, "")
	if files.CodeOf(err) != files.Invalid {
		t.Fatalf("oversized control reply returned %v", err)
	}
}
