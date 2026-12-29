package sftp

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"sync/atomic"

	"github.com/jiri-one/easyfile/backend/internal/files"
)

type listing struct {
	entries, bytes int64
	cancel         context.CancelCauseFunc
}

type packets struct {
	in     *bufio.Reader
	left   int64
	slot   chan struct{}
	active atomic.Pointer[listing]
}

// ReadDirContext keeps every batch, so count SSH_FXP_NAME replies before handing them over.
func (r *packets) Read(p []byte) (int, error) {
	const names = 104
	if r.left == 0 {
		header, err := r.in.Peek(5)
		if err != nil {
			return 0, err
		}
		r.left = int64(binary.BigEndian.Uint32(header)) + 4
		if l := r.active.Load(); l != nil && header[4] == names && r.left >= 13 {
			h, err := r.in.Peek(13)
			if err != nil {
				return 0, err
			}
			l.entries -= int64(binary.BigEndian.Uint32(h[9:]))
			l.bytes -= r.left
			if l.entries < 0 || l.bytes < 0 {
				l.cancel(&files.Error{Code: files.Invalid, Err: errors.New("SFTP listing too large")})
			}
		}
	}
	n, err := r.in.Read(p[:min(int64(len(p)), r.left)])
	r.left -= int64(n)
	return n, err
}

func (f *FS) readDir(ctx context.Context, dir string, entries, size int64) ([]os.FileInfo, error) {
	select {
	case f.packets.slot <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-f.packets.slot }()
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	f.packets.active.Store(&listing{entries: entries, bytes: size, cancel: cancel})
	defer f.packets.active.Store(nil)
	names, err := f.client.ReadDirContext(ctx, dir)
	if cause := context.Cause(ctx); cause != nil {
		return nil, cause
	}
	return names, err
}
