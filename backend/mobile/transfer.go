package main

import (
	"io"
	"net/http"
	"path"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/server"
)

// Many small files come in many requests, with short breaks between them.
const pause = 5 * time.Second

type transfer struct {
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
		if !b.reached.Swap(true) {
			b.wake()
		}
		content := r.URL.Path == "/v1/content"
		if r.Method == "GET" && !content {
			next.ServeHTTP(w, r)
			return
		}
		b.requests.Add(1)
		b.wake()
		defer time.AfterFunc(pause, func() { b.requests.Add(-1); b.wake() })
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
				w = download{w, f}
			}
			b.files.Store(f, nil)
			defer b.files.Delete(f)
		}
		next.ServeHTTP(w, r)
	})
}

// transfer picks the largest file, because several go at once.
func (b *backend) transfer() transfer {
	var largest transfer
	b.files.Range(func(key, _ any) bool {
		if f := key.(*file); f.total.Load() >= largest.Total {
			largest = transfer{f.name, f.done.Load(), f.total.Load()}
		}
		return true
	})
	for _, job := range b.jobs() {
		if job.State == api.Running && job.Bytes.Total > largest.Total {
			largest = transfer{job.Current, job.Bytes.Done, job.Bytes.Total}
		}
	}
	return largest
}
