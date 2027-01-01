package main

import (
	"io"
	"net/http"
	"path"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
	"github.com/jiri-one/easyfile/backend/internal/server"
)

// Many small files come in many requests, with short breaks between them.
const pause = 5 * time.Second

type traffic struct {
	Reached     bool // Another machine has come through the current networks.
	Moving      bool
	Name        string
	Done, Total int64
}

type file struct {
	name        string
	done, total atomic.Int64
}

type upload struct {
	io.ReadCloser
	*file
}

func (u upload) Read(p []byte) (int, error) {
	n, err := u.ReadCloser.Read(p)
	u.done.Add(int64(n))
	return n, err
}

type download struct {
	http.ResponseWriter
	*file
}

func (d download) Unwrap() http.ResponseWriter { return d.ResponseWriter }

func (d download) WriteHeader(status int) {
	size, _ := strconv.ParseInt(d.Header().Get("Content-Length"), 10, 64)
	d.total.Store(size)
	d.ResponseWriter.WriteHeader(status)
}

func (d download) Write(p []byte) (int, error) {
	// A machine that stopped reading would keep this one awake.
	http.NewResponseController(d.ResponseWriter).SetWriteDeadline(time.Now().Add(remote.Timeout))
	n, err := d.ResponseWriter.Write(p)
	d.done.Add(int64(n))
	return n, err
}

func (b *backend) follow(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if server.Machine(r.Context()) == "" {
			next.ServeHTTP(w, r)
			return
		}
		b.reached.Store(true)
		content := r.URL.Path == "/v1/content"
		if r.Method == "GET" && !content {
			next.ServeHTTP(w, r)
			return
		}
		if b.requests.Add(1) == 1 {
			b.wake()
		}
		defer time.AfterFunc(pause, func() {
			if b.requests.Add(-1) == 0 {
				b.wake()
			}
		})
		if content {
			query := r.URL.Query()
			f := &file{name: path.Base(query.Get("path"))}
			if r.Method == "PUT" {
				done, _ := strconv.ParseInt(query.Get("offset"), 10, 64)
				total, _ := strconv.ParseInt(query.Get("size"), 10, 64)
				f.done.Store(done)
				f.total.Store(total)
				r.Body = upload{r.Body, f}
			} else {
				defer http.NewResponseController(w).SetWriteDeadline(time.Time{})
				w = download{w, f}
			}
			b.files.Store(f, nil)
			defer b.files.Delete(f)
		}
		next.ServeHTTP(w, r)
	})
}

// traffic names the largest file, because several go at once.
func (b *backend) traffic() traffic {
	t := traffic{Reached: b.reached.Load(), Moving: b.requests.Load() > 0}
	b.files.Range(func(key, _ any) bool {
		if f := key.(*file); f.total.Load() >= t.Total {
			t.Name, t.Done, t.Total = f.name, f.done.Load(), f.total.Load()
		}
		return true
	})
	for _, job := range b.jobs() {
		if job.State != api.Scanning && job.State != api.Running {
			continue
		}
		t.Moving = true
		if job.Bytes.Total > t.Total {
			t.Name, t.Done, t.Total = job.Current, job.Bytes.Done, job.Bytes.Total
		}
	}
	return t
}
