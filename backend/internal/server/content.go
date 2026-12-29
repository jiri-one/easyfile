package server

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
)

type uploadBody struct {
	io.ReadCloser
	control *http.ResponseController
}

func (b *uploadBody) Read(p []byte) (int, error) {
	b.control.SetReadDeadline(time.Now().Add(remote.Timeout))
	n, err := b.ReadCloser.Read(p)
	if err == nil || err == io.EOF {
		b.control.SetReadDeadline(time.Time{})
	}
	return n, err
}

func putOptions(r *http.Request) (files.PutOptions, error) {
	q := r.URL.Query()
	o := files.PutOptions{
		Part: q.Get("part"), Stage: q.Get("stage"), Size: -1,
		Replace: q.Get("replace") != "" && q.Get("replace") != "0", Sync: q.Get("sync") == "1",
	}
	if q.Has("offset") {
		v, err := strconv.ParseInt(q.Get("offset"), 10, 64)
		if err != nil || v < 0 || o.Part == "" && v != 0 {
			return o, invalid
		}
		o.Offset = v
	}
	if q.Has("size") {
		v, err := strconv.ParseInt(q.Get("size"), 10, 64)
		if err != nil || v < o.Offset {
			return o, invalid
		}
		o.Size = v
	} else if r.ContentLength >= 0 {
		o.Size = r.ContentLength + o.Offset
	}
	if q.Has("mode") {
		v, err := strconv.ParseUint(q.Get("mode"), 10, 9)
		if err != nil {
			return o, invalid
		}
		m := uint32(v)
		o.Mode = &m
	}
	if q.Has("modified") {
		v, err := strconv.ParseInt(q.Get("modified"), 10, 64)
		if err != nil {
			return o, invalid
		}
		o.Modified = &v
	}
	return o, nil
}

func getContent(w http.ResponseWriter, r *http.Request, f files.FS, p string) {
	ctx := r.Context()
	var size, modified int64
	var content io.ReadSeeker
	switch f.(type) {
	case *local.FS, *ticketFS:
		in, err := f.Open(ctx, p, 0)
		if err != nil {
			writeError(w, err)
			return
		}
		defer in.Close()
		file := in.(*os.File)
		info, err := file.Stat()
		if err != nil {
			writeError(w, err)
			return
		}
		size, modified = info.Size(), info.ModTime().UnixNano()
		content = file
		if size <= remote.SnapshotLimit && r.Header.Get("If-Match") == remote.ETag(size, modified) {
			// A small copy can check both ends of the read in one HTTP request.
			data := make([]byte, size)
			_, err := io.ReadFull(file, data)
			d, statErr := f.Stat(ctx, p)
			if statErr != nil {
				writeError(w, statErr)
				return
			}
			if d.Entry.Kind != files.File || d.Entry.Size != size || d.Entry.Modified != modified {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			if err != nil {
				writeError(w, err)
				return
			}
			content = bytes.NewReader(data)
		}
	default:
		d, err := f.Stat(ctx, p)
		if err != nil {
			writeError(w, err)
			return
		}
		size, modified = d.Entry.Size, d.Entry.Modified
		remote := &rangeReader{ctx: ctx, fs: f, path: p, size: size}
		defer remote.close()
		content = remote
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("ETag", remote.ETag(size, modified))
	http.ServeContent(w, r, "", time.Unix(0, modified), content)
}

type rangeReader struct {
	ctx       context.Context
	fs        files.FS
	path      string
	size, pos int64
	reader    io.ReadCloser
}

func (s *rangeReader) close() {
	if s.reader != nil {
		s.reader.Close()
		s.reader = nil
	}
}

func (s *rangeReader) Read(p []byte) (int, error) {
	if s.reader == nil {
		r, err := s.fs.Open(s.ctx, s.path, s.pos)
		if err != nil {
			return 0, err
		}
		s.reader = r
	}
	n, err := s.reader.Read(p)
	s.pos += int64(n)
	return n, err
}

func (s *rangeReader) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekEnd:
		offset += s.size
	case io.SeekCurrent:
		offset += s.pos
	}
	if offset < 0 {
		return 0, invalid
	}
	if offset != s.pos {
		s.close()
		s.pos = offset
	}
	return offset, nil
}
