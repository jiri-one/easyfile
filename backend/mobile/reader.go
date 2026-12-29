package main

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type reader struct {
	fs           files.FS
	path         string
	size, offset int64
	stream       io.ReadCloser
	cancel       context.CancelFunc
}

func (b *backend) open(fs, path string) (*reader, error) {
	if fs == "" || fs == api.Local || !local.ValidPath(path) {
		return nil, errors.New("invalid remote location")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	f, err := b.Resolve(ctx, api.Location{FS: fs, Path: path})
	if err != nil {
		return nil, err
	}
	d, err := f.Stat(ctx, path)
	if err != nil {
		return nil, err
	}
	if d.Entry.Kind == files.Dir {
		return nil, errors.New("cannot open a directory")
	}
	return &reader{fs: f, path: path, size: d.Entry.Size}, nil
}

func (r *reader) close() {
	if r.stream != nil {
		r.cancel()
		r.stream.Close()
		r.stream = nil
	}
}

func (r *reader) read(offset int64, data []byte) (int, error) {
	if offset < 0 {
		return 0, errors.New("negative offset")
	}
	if offset >= r.size || len(data) == 0 {
		return 0, nil
	}
	if offset != r.offset {
		r.close()
	}
	if r.stream == nil {
		ctx, cancel := context.WithCancel(context.Background())
		stream, err := r.fs.Open(ctx, r.path, offset)
		if err != nil {
			cancel()
			return 0, err
		}
		r.stream, r.cancel, r.offset = stream, cancel, offset
	}
	data = data[:min(int64(len(data)), r.size-offset)]
	n, err := io.ReadFull(r.stream, data)
	r.offset += int64(n)
	if err != nil || r.offset == r.size {
		r.close()
	}
	return n, err
}
