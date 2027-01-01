package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/config"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
	"github.com/jiri-one/easyfile/backend/internal/jobs"
	"github.com/jiri-one/easyfile/backend/internal/peer"
	"github.com/jiri-one/easyfile/backend/internal/server"
)

func testFolder(t *testing.T) string {
	dir, interfaces := t.TempDir(), peer.Interfaces
	t.Setenv("HOME", dir)
	listen = "127.0.0.1:0"
	t.Cleanup(func() { peer.Interfaces, peer.Control, listen = interfaces, nil, "" })
	return dir
}

func TestLoopbackListener(t *testing.T) {
	dir := testFolder(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b, err := start(ctx, options{Name: "phone", Dir: dir, Storage: []string{dir}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		if err := <-b.done; err != nil {
			t.Error(err)
		}
	}()
	out := httptest.NewRecorder()
	b.ServeHTTP(out, httptest.NewRequest("POST", "/v1/pairing", nil))
	var pairing api.Pairing
	if err := json.Unmarshal(out.Body.Bytes(), &pairing); err != nil || len(pairing.Addresses) != 1 {
		t.Fatalf("pairing addresses: %v, %v", pairing.Addresses, err)
	}
	address, err := net.ResolveTCPAddr("tcp", pairing.Addresses[0])
	if err != nil || !address.IP.IsLoopback() || address.Port == 0 {
		t.Fatalf("loopback address: %v, %v", address, err)
	}
	if err := b.stopWork(); err != nil || b.progress().Listening {
		t.Fatal("still listening", err)
	}
	if conn, err := net.DialTCP("tcp", nil, address); err == nil {
		conn.Close()
		t.Fatal("accepted a connection after the stop")
	}
}

func TestAccessThatWasOpenStaysClosed(t *testing.T) {
	dir := testFolder(t)
	begin := func() (*backend, func()) {
		ctx, cancel := context.WithCancel(t.Context())
		b, err := start(ctx, options{Name: "watch", Dir: dir, Storage: []string{dir}})
		if err != nil {
			t.Fatal(err)
		}
		return b, func() {
			cancel()
			if err := <-b.done; err != nil {
				t.Error(err)
			}
		}
	}
	expect := func(b *backend, status int) {
		t.Helper()
		out := httptest.NewRecorder()
		b.ServeHTTP(out, httptest.NewRequest("POST", "/v1/pairing", nil))
		if out.Code != status {
			t.Error(out.Code)
		}
	}
	b, end := begin()
	for range 2 {
		if err := b.stopWork(); err != nil {
			t.Error(err)
		}
		expect(b, http.StatusBadGateway)
		if err := b.SetListen(true); err != nil {
			t.Error(err)
		}
		expect(b, http.StatusOK)
	}
	end()
	listen = ""
	b, end = begin()
	expect(b, http.StatusBadGateway)
	end()
}

func TestConnectionsKeepToTheBoundNetwork(t *testing.T) {
	dir := testFolder(t)
	b, err := start(t.Context(), options{Name: "watch", Dir: dir, Storage: []string{dir}})
	if err != nil {
		t.Fatal(err)
	}
	other, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	var reached atomic.Bool
	go func() {
		for {
			conn, err := other.Accept()
			if err != nil {
				return
			}
			reached.Store(true)
			conn.Close()
		}
	}()
	for _, test := range []struct {
		network network
		reached bool
	}{{network{Name: "lo", Bound: true}, true}, {network{Name: "missing", Bound: true}, false}, {network{Name: "missing"}, true}} {
		reached.Store(false)
		b.setNetworks([]network{test.network})
		client := remote.New(api.Peer{Address: other.Addr().String()})
		if _, err := client.Stats(t.Context(), []string{}); err == nil {
			t.Error("a closed connection answered")
		}
		if got := reached.Load(); got != test.reached {
			t.Errorf("%+v: reached %v", test.network, got)
		}
	}
}

func TestTransferOfAnotherMachine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager, err := jobs.New(t.TempDir(), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		b := &backend{changed: make(chan struct{}, 1), Server: &server.Server{Jobs: manager}}
		read := b.follow(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { io.Copy(io.Discard, r.Body) }))
		expect := func(when string, want traffic) {
			t.Helper()
			synctest.Wait()
			if got := b.traffic(); got != want {
				t.Errorf("%s: %+v", when, got)
			}
		}
		told := func(want int) {
			t.Helper()
			if got := len(b.changed); got != want {
				t.Errorf("told %d times", got)
			}
			if want > 0 {
				<-b.changed
			}
		}
		request := httptest.NewRequestWithContext
		pc := server.WithMachine(t.Context(), "pc", nil)

		read.ServeHTTP(nil, request(t.Context(), "PUT", "/v1/content?path=/s/own", nil))
		expect("own request", traffic{})
		read.ServeHTTP(nil, request(pc, "GET", "/v1/list?path=/s", nil))
		expect("browsing", traffic{Reached: true})
		told(0)

		body, sender := io.Pipe()
		go read.ServeHTTP(nil, request(pc, "PUT", "/v1/content?path=/s/app.apk&offset=4&size=10", body))
		sender.Write([]byte("abc"))
		expect("upload", traffic{true, true, "app.apk", 7, 10})
		told(1)
		go read.ServeHTTP(nil, request(pc, "PUT", "/v1/content?path=/s/note&size=1", strings.NewReader("")))
		expect("a smaller file beside it", traffic{true, true, "app.apk", 7, 10})
		sender.Close()
		expect("between two files", traffic{Reached: true, Moving: true})
		told(0)
		time.Sleep(pause)
		expect("after the last one", traffic{Reached: true})
		told(1)

		b.follow(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "10")
			w.WriteHeader(http.StatusOK)
			w.Write([]byte("0123"))
			if got := b.traffic(); got != (traffic{true, true, "photo.png", 4, 10}) {
				t.Errorf("download: %+v", got)
			}
			if http.NewResponseController(w).Flush() != nil {
				t.Error("the handler lost the connection")
			}
		})).ServeHTTP(httptest.NewRecorder(), request(pc, "GET", "/v1/content?path=/s/photo.png", nil))
		b.setNetworks(nil)
		time.Sleep(pause)
		expect("another network", traffic{})

		film, connection := request(pc, "GET", "/v1/content?path=/s/film", nil), &asleep{ResponseWriter: httptest.NewRecorder()}
		go b.follow(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Write([]byte("0123"))
		})).ServeHTTP(connection, film)
		time.Sleep(remote.Timeout)
		expect("a machine fell asleep", traffic{Reached: true, Moving: true})
		time.Sleep(pause)
		expect("its download ended", traffic{Reached: true})
		if !connection.deadline.IsZero() {
			t.Error("the next answer on the connection has no time left")
		}
	})
}

type asleep struct {
	http.ResponseWriter
	deadline time.Time
}

func (a *asleep) SetWriteDeadline(t time.Time) error {
	a.deadline = t
	return nil
}

func (a *asleep) Write([]byte) (int, error) {
	if a.deadline.IsZero() {
		time.Sleep(time.Hour)
	}
	time.Sleep(time.Until(a.deadline))
	return 0, os.ErrDeadlineExceeded
}

// slow waits for the test before it lists a folder and before it writes out the data.
type slow struct {
	*local.FS
	next chan struct{}
}

func (s slow) List(ctx context.Context, dir string) ([]files.Entry, error) {
	<-s.next
	return s.FS.List(ctx, dir)
}

func (s slow) OpenDisk(ctx context.Context, name string) (files.Disk, error) {
	disk, err := s.FS.OpenDisk(ctx, name)
	return slowDisk{disk, s.next}, err
}

type slowDisk struct {
	files.Disk
	next chan struct{}
}

func (d slowDisk) Flush(ctx context.Context) error {
	<-d.next
	return d.Disk.Flush(ctx)
}

func TestTransferOfThisMachine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, next := t.TempDir(), make(chan struct{})
		if err := errors.Join(os.Mkdir(dir+"/album", 0700), os.Mkdir(dir+"/to", 0700), os.WriteFile(dir+"/album/song", []byte("new"), 0600)); err != nil {
			t.Fatal(err)
		}
		manager, err := jobs.New(t.TempDir(), place{slow{&local.FS{Home: dir}, next}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		b := backend{Server: &server.Server{Jobs: manager}}
		job, err := manager.Start("", api.JobSpec{
			Kind: api.Copy, Sources: []api.Location{{Path: dir + "/album"}}, Dest: &api.Location{Path: dir + "/to"},
		})
		if err != nil {
			t.Fatal(err)
		}
		var reading, writing bool
		for {
			synctest.Wait()
			if job, err = manager.Get("", job.ID); err != nil || job.Finished != 0 {
				break
			}
			reading = reading || job.State == api.Scanning
			writing = writing || job.Flushing && job.Bytes.Done == job.Bytes.Total
			if !b.traffic().Moving {
				t.Errorf("access would close: %+v", job)
			}
			next <- struct{}{}
		}
		if job.State != api.Done || !reading || !writing || b.traffic() != (traffic{}) {
			t.Error(err, job.State, reading, writing, b.traffic())
		}
	})
}

func TestStopEndsWhatACrashInterrupted(t *testing.T) {
	dir := testFolder(t)
	for _, folder := range []string{dir + "/from", dir + "/to"} {
		if err := errors.Join(os.Mkdir(folder, 0700), os.WriteFile(folder+"/one", []byte(folder), 0600)); err != nil {
			t.Fatal(err)
		}
	}
	var job api.Job
	for _, state := range []api.JobState{api.Asking, api.Cancelled} {
		ctx, cancel := context.WithCancel(t.Context())
		b, err := start(ctx, options{Name: "watch", Dir: dir, Storage: []string{dir}})
		if err != nil {
			t.Fatal(err)
		}
		if state == api.Asking {
			job, err = b.Jobs.Start("", api.JobSpec{
				Kind: api.Copy, Sources: []api.Location{{Path: dir + "/from/one"}}, Dest: &api.Location{Path: dir + "/to"}, Conflicts: api.Ask,
			})
		} else {
			err = b.stopWork()
		}
		if err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(3 * time.Second); job.State != state; time.Sleep(time.Millisecond) {
			if job, err = b.Jobs.Get("", job.ID); err != nil || time.Now().After(end) {
				t.Fatal(job.State, err)
			}
		}
		cancel()
		if err := <-b.done; err != nil {
			t.Error(err)
		}
	}
}

func TestStopOnBusyDisk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		for _, folder := range []string{dir + "/from", dir + "/to"} {
			if err := errors.Join(os.Mkdir(folder, 0700), os.WriteFile(folder+"/one", nil, 0600)); err != nil {
				t.Fatal(err)
			}
		}
		manager, err := jobs.New(dir, place{&local.FS{Home: dir}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		b := backend{Server: &server.Server{Jobs: manager, Dirs: config.Dirs{Config: dir}}}
		for _, busy := range []time.Duration{9 * time.Second, 11 * time.Second} {
			b.ListenOn("")
			b.SetListen = func(bool) error {
				// A paired machine can start a copy until the listener closes.
				time.Sleep(time.Second)
				_, err := manager.Start("", api.JobSpec{
					Kind: api.Copy, Sources: []api.Location{{Path: dir + "/from/one"}},
					Dest: &api.Location{Path: dir + "/to"}, Conflicts: api.Ask,
				})
				time.Sleep(busy - time.Second)
				return err
			}
			began := time.Now()
			err := b.stopWork()
			took := time.Since(began)
			time.Sleep(2 * time.Second)
			if (err != nil) != (busy > 10*time.Second) || took != min(busy, 10*time.Second) || b.progress() != (progress{}) {
				t.Errorf("busy for %v: %v after %v, %+v", busy, err, took, b.progress())
			}
		}
	})
}

func TestFailedStart(t *testing.T) {
	dir, resolver := testFolder(t), net.DefaultResolver
	listen = "phone.invalid:0"
	// The slow lookup holds the backend when its socket is already open.
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		time.Sleep(20 * time.Millisecond)
		return nil, errors.New("offline")
	}}
	t.Cleanup(func() { net.DefaultResolver = resolver })
	if _, err := start(t.Context(), options{Name: "phone", Dir: dir, Storage: []string{dir}}); err == nil {
		t.Fatal("reported a backend that did not start")
	}
}

func TestService(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	original := peer.Interfaces
	t.Cleanup(func() { peer.Interfaces = original })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	folder, card := filepath.Join(dir, "phone"), filepath.Join(dir, "card")
	for _, path := range []string{folder, card} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path+"/one", []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	b, err := start(ctx, options{Name: "My phone", Dir: dir, Storage: []string{folder}})
	if err != nil {
		t.Fatal(err)
	}
	b.storage.Store(&[]string{folder, card})
	defer func() {
		cancel()
		if err := <-b.done; err != nil {
			t.Error(err)
		}
	}()
	if name := b.Settings().Name; name != "My phone" {
		t.Error(name)
	}
	places, err := b.Local.Places(ctx)
	if err != nil || len(places) != 2 || places[0].Path != folder || places[1].Path != card || b.Dirs.Home != folder {
		t.Fatalf("places: %v, %v", places, err)
	}
	address := &net.TCPAddr{Port: api.Port}
	b.setNetworks([]network{
		{Name: "tun", Index: 3, Tunnel: true, Addresses: []string{"10.0.0.2"}},
		{Name: "wifi", Index: 2, Addresses: []string{"192.0.2.1", "127.0.0.1", "fe80::1"}},
	})
	if got := peer.Addresses(address); !slices.Equal(got, []string{"192.0.2.1:13279", "10.0.0.2:13279"}) {
		t.Fatal(got)
	}
	b.setNetworks(nil)
	if got := peer.Addresses(address); len(got) != 0 {
		t.Fatal(got)
	}
	wait := func(want func(progress) bool) progress {
		t.Helper()
		timer := time.NewTimer(3 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-b.changed:
				p := b.progress()
				if want(p) {
					return p
				}
			case <-timer.C:
				t.Fatalf("notification timeout: %+v", b.progress())
			}
		}
	}
	idle := func(p progress) bool { return !p.Listening && !p.Moving && p.Count == 0 }
	wait(idle)
	job, err := b.Jobs.Start("", api.JobSpec{Kind: api.Copy, Sources: []api.Location{{Path: folder + "/one"}}, Dest: &api.Location{Path: card}, Conflicts: api.Ask})
	if err != nil {
		t.Fatal(err)
	}
	p := wait(func(p progress) bool { return p.Count == 1 && p.State == api.Asking })
	if p.Moving || b.traffic().Moving || p.Kind != api.Copy {
		t.Fatal(p)
	}
	removal, err := b.Jobs.Start("", api.JobSpec{Kind: api.Delete, Sources: []api.Location{{Path: folder + "/one"}}})
	if err != nil || removal.State != api.Waiting {
		t.Fatal(removal.State, err)
	}
	if err = b.stopWork(); err != nil {
		t.Fatal(err)
	}
	wait(idle)
	removal, err = b.Jobs.Get("", removal.ID)
	if err != nil || removal.State != api.Cancelled {
		t.Fatal(removal.State, err)
	}
	if _, err := os.Stat(folder + "/one"); err != nil {
		t.Fatal(err)
	}
	job, err = b.Jobs.Get("", job.ID)
	if err != nil || job.State != api.Cancelled {
		t.Fatal(job.State, err)
	}
}

func TestChangedMedia(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMedia()
		expect := func(wait time.Duration, names ...string) {
			t.Helper()
			began, got := time.Now(), m.next()
			slices.Sort(got)
			if took := time.Since(began); !slices.Equal(got, names) || took != wait {
				t.Fatal(got, took)
			}
		}
		go func() {
			for _, name := range []string{"/s/album/one", "/s/album", "/s/album/two", "/s/album 2/one"} {
				m.add(name)
				time.Sleep(900 * time.Millisecond)
			}
		}()
		expect(4*time.Second, "/s/album", "/s/album 2/one")
		m.add("/s/hidden/.nomedia")
		expect(time.Second, "/s/hidden")
		go func() {
			for i := range 100_000 {
				m.add("/s/many/" + strconv.Itoa(i))
				time.Sleep(time.Millisecond)
			}
		}()
		expect(time.Minute, "/s/many")
		time.Sleep(time.Minute)
		m.next()
		m.add("/s/note")
		for i := range 2000 {
			m.add("/s/music/" + strconv.Itoa(i) + "/cover")
		}
		if got := m.next(); len(got) != 2001 {
			t.Fatal(len(got), got[0])
		}
		// A change can come between the end of the wait and the reading.
		m.changed <- struct{}{}
		if got, _ := json.Marshal(m.next()); string(got) != "[]" {
			t.Fatal(string(got))
		}
	})
}

type place struct{ fs files.FS }

func (p place) Resolve(context.Context, api.Location) (files.FS, error) { return p.fs, nil }

func TestProxy(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/č🗒.txt"
	if err := os.WriteFile(path, []byte("0123456789"), 0600); err != nil {
		t.Fatal(err)
	}
	b := backend{Server: &server.Server{Resolver: place{&local.FS{Home: dir}}}}
	for _, location := range []api.Location{{FS: "", Path: path}, {FS: api.Local, Path: path}, {FS: "nas", Path: "../one"}} {
		if _, err := b.open(location.FS, location.Path); err == nil {
			t.Fatalf("granted %v", location)
		}
	}
	r, err := b.open("nas", path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.close()
	if r.size != 10 {
		t.Fatal(r.size)
	}
	for _, test := range []struct {
		offset int64
		want   string
	}{{0, "012"}, {3, "345"}, {8, "89"}, {10, ""}, {1, "123"}, {17, ""}} {
		var data [3]byte
		n, err := r.read(test.offset, data[:])
		if err != nil || string(data[:n]) != test.want {
			t.Fatalf("read at %d: %q, %v", test.offset, data[:n], err)
		}
	}
	if _, err := r.read(-1, make([]byte, 1)); err == nil {
		t.Fatal("negative offset")
	}
}
