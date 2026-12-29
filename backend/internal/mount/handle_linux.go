//go:build linux && !android && (amd64 || arm64)

package mount

import (
	"context"
	"io"
	"os"
	"path"
	"sync"
	"syscall"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type handle struct {
	mu             sync.Mutex
	node           *node
	place          files.FS
	name           string
	tag            string
	entry          files.Entry
	stream         io.ReadCloser
	cancel         context.CancelFunc
	buffer         []byte
	start          int64
	temp           *os.File
	created, dirty bool
	attrs          files.Attributes
}

func (n *node) Open(ctx context.Context, flags uint32) (fs.FileHandle, uint32, syscall.Errno) {
	f, l, code := n.target(ctx)
	if code != 0 {
		return nil, 0, code
	}
	d, err := f.Stat(ctx, l.Path)
	if err != nil {
		return nil, 0, errno(err)
	}
	if d.Entry.Kind != files.File {
		return nil, 0, syscall.EINVAL
	}
	h := &handle{node: n, place: f, name: l.Path, entry: d.Entry, tag: d.ETag}
	if flags&syscall.O_ACCMODE != syscall.O_RDONLY {
		if err := h.edit(ctx, flags&syscall.O_TRUNC != 0); err != nil {
			return nil, 0, errno(err)
		}
	}
	n.mount.opened.Add(1)
	return h, 0, 0
}

func (n *node) Create(ctx context.Context, name string, flags, perm uint32,
	out *fuse.EntryOut) (*fs.Inode, fs.FileHandle, uint32, syscall.Errno) {
	f, l, code := n.target(ctx)
	if code != 0 {
		return nil, nil, 0, code
	}
	child := &node{mount: n.mount}
	e := files.Entry{Kind: files.File, Mode: perm & 0777, Name: local.Encode(name)}
	h := &handle{node: child, place: f, name: path.Join(l.Path, e.Name), entry: e, created: true}
	if err := h.edit(ctx, true); err != nil {
		return nil, nil, 0, errno(err)
	}
	attr(&out.Attr, e)
	n.mount.opened.Add(1)
	return n.NewInode(ctx, child, fs.StableAttr{Mode: out.Mode}), h, 0, 0
}

func (h *handle) edit(ctx context.Context, truncate bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := h.node
	n.mu.Lock()
	if n.writer != nil {
		n.mu.Unlock()
		return syscall.EBUSY
	}
	n.writer = h
	n.mu.Unlock()
	tmp, err := os.CreateTemp(n.mount.edits, "edit-")
	if err == nil && !truncate {
		var r io.ReadCloser
		r, err = h.place.Open(ctx, h.name, 0)
		if err == nil {
			var size int64
			size, err = io.Copy(tmp, io.LimitReader(r, h.entry.Size+1))
			if e := r.Close(); err == nil {
				err = e
			}
			if err == nil && size != h.entry.Size {
				err = io.ErrUnexpectedEOF
			}
		}
	}
	if err != nil {
		if tmp != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
		n.mu.Lock()
		n.writer = nil
		n.mu.Unlock()
		return err
	}
	h.dirty = truncate
	h.temp = tmp
	mode := h.entry.Mode & 0777
	h.attrs.Mode = &mode
	return nil
}

func (h *handle) stop() {
	if h.cancel != nil {
		h.cancel()
		h.cancel = nil
	}
	if h.stream != nil {
		h.stream.Close()
		h.stream = nil
	}
}

type rangeReader interface {
	ReadRange(ctx context.Context, path string, b []byte, off, size int64) error
}

func (h *handle) readStream(ctx context.Context, off int64, b []byte) error {
	if f, ok := h.place.(rangeReader); ok {
		return f.ReadRange(ctx, h.name, b, off, h.entry.Size)
	}
	var streamCtx context.Context
	if h.stream == nil {
		streamCtx, h.cancel = context.WithCancel(h.node.mount.ctx)
	}
	// The stream can outlive a successful request, but must stop on interruption.
	interrupt := context.AfterFunc(ctx, h.cancel)
	var err error
	if h.stream == nil {
		h.stream, err = h.place.Open(streamCtx, h.name, off)
	}
	if err == nil {
		_, err = io.ReadFull(h.stream, b)
	}
	if !interrupt() {
		return ctx.Err()
	}
	return err
}

func (h *handle) fill(ctx context.Context, off int64) error {
	if off != h.start+int64(len(h.buffer)) {
		h.stop()
	}
	if h.buffer == nil {
		h.buffer = make([]byte, 0, 512<<10)
	}
	h.start = off
	h.buffer = h.buffer[:min(int64(cap(h.buffer)), h.entry.Size-off)]
	err := h.readStream(ctx, off, h.buffer)
	if err != nil || off+int64(len(h.buffer)) == h.entry.Size {
		h.stop()
	}
	if err != nil {
		h.buffer = h.buffer[:0]
	}
	return err
}

func (h *handle) Read(ctx context.Context, dest []byte, off int64) (fuse.ReadResult, syscall.Errno) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if ctx.Err() != nil {
		return nil, errno(ctx.Err())
	}
	if h.temp != nil {
		n, err := h.temp.ReadAt(dest, off)
		if err != nil && err != io.EOF {
			return nil, errno(err)
		}
		return fuse.ReadResultData(dest[:n]), 0
	}
	n := 0
	for n < len(dest) && off < h.entry.Size {
		if off < h.start || off >= h.start+int64(len(h.buffer)) {
			if err := h.fill(ctx, off); err != nil {
				return nil, errno(err)
			}
		}
		k := copy(dest[n:], h.buffer[off-h.start:])
		n += k
		off += int64(k)
	}
	return fuse.ReadResultData(dest[:n]), 0
}

func (h *handle) Write(ctx context.Context, data []byte, off int64) (uint32, syscall.Errno) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.temp == nil {
		return 0, syscall.EBADF
	}
	h.dirty = true
	h.attrs.Modified = nil
	n, err := h.temp.WriteAt(data, off)
	return uint32(n), errno(err)
}

func (h *handle) Getattr(ctx context.Context, out *fuse.AttrOut) syscall.Errno {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.entry
	if h.temp != nil {
		info, err := h.temp.Stat()
		if err != nil {
			return errno(err)
		}
		e.Size, e.Modified, e.Mode = info.Size(), info.ModTime().UnixNano(), *h.attrs.Mode
		if h.attrs.Modified != nil {
			e.Modified = *h.attrs.Modified
		}
	}
	attr(&out.Attr, e)
	return 0
}

func (h *handle) Flush(ctx context.Context) syscall.Errno {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.dirty {
		return 0
	}
	size, err := h.temp.Stat()
	if err != nil {
		return errno(err)
	}
	name := h.node.location().Path
	if !h.created {
		d, err := h.place.Stat(ctx, name)
		if err != nil {
			return errno(err)
		}
		e := d.Entry
		if e.Kind != files.File || e.Modified != h.entry.Modified || e.Size != h.entry.Size || d.ETag != h.tag {
			return syscall.ESTALE
		}
	}
	var stored string
	o := files.PutOptions{Attributes: h.attrs, Size: size.Size(), Replace: !h.created, Sync: true, StoredETag: &stored}
	if !h.created && h.tag != "" {
		ctx = files.WithReplacement(ctx, h.tag)
	}
	if err = h.place.Put(ctx, name, io.NewSectionReader(h.temp, 0, o.Size), o); err != nil {
		if !h.created && files.CodeOf(err) == files.Exists {
			return syscall.ESTALE
		}
		return errno(err)
	}
	d, err := h.place.Stat(ctx, name)
	if err != nil {
		return errno(err)
	}
	if stored != "" && d.ETag != stored {
		return syscall.ESTALE
	}
	h.entry, h.tag = d.Entry, d.ETag
	h.dirty, h.created = false, false
	return 0
}

func (h *handle) Fsync(ctx context.Context, flags uint32) syscall.Errno {
	if h.temp != nil {
		if err := h.temp.Sync(); err != nil {
			return errno(err)
		}
	}
	return h.Flush(ctx)
}

func (h *handle) Release(ctx context.Context) syscall.Errno {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stop()
	if h.temp != nil {
		h.node.mu.Lock()
		h.node.writer = nil
		h.node.mu.Unlock()
		h.temp.Close()
		if !h.dirty {
			os.Remove(h.temp.Name())
		}
	}
	h.node.mount.opened.Add(-1)
	return 0
}

func (n *node) Setattr(ctx context.Context, fh fs.FileHandle,
	in *fuse.SetAttrIn, out *fuse.AttrOut) syscall.Errno {
	size, resize := in.GetSize()
	var a files.Attributes
	if mode, ok := in.GetMode(); ok {
		mode &= 0777
		a.Mode = &mode
	}
	if t, ok := in.GetMTime(); ok {
		v := t.UnixNano()
		a.Modified = &v
	}
	n.mu.Lock()
	h := n.writer
	n.mu.Unlock()
	temporary := resize && h == nil
	if temporary {
		flags := uint32(syscall.O_RDWR)
		if size == 0 {
			flags |= syscall.O_TRUNC
		}
		file, _, code := n.Open(ctx, flags)
		if code != 0 {
			return code
		}
		h = file.(*handle)
		defer h.Release(ctx)
	}
	if h != nil {
		h.mu.Lock()
		if resize {
			if err := h.temp.Truncate(int64(size)); err != nil {
				h.mu.Unlock()
				return errno(err)
			}
			h.dirty = true
		}
		if a.Mode != nil {
			h.attrs.Mode = a.Mode
			h.dirty = true
		}
		if a.Modified != nil {
			h.attrs.Modified = a.Modified
			h.dirty = true
		}
		h.mu.Unlock()
		if temporary {
			if code := h.Flush(ctx); code != 0 {
				return code
			}
		}
	} else if a.Mode != nil || a.Modified != nil {
		f, l, code := n.target(ctx)
		if code != 0 {
			return code
		}
		if err := f.SetAttributes(ctx, l.Path, a); err != nil {
			return errno(err)
		}
	}
	return n.Getattr(ctx, fh, out)
}
