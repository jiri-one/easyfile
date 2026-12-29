//go:build linux && !android && (amd64 || arm64)

package mount

import (
	"context"
	"errors"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"
	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type Mount struct {
	mu          sync.Mutex
	dir, edits  string
	resolver    Resolver
	connections func() []api.Connection
	server      *fuse.Server
	opened      atomic.Int64
	ctx         context.Context
	cancel      context.CancelFunc
}

func New(runtime, state string, r Resolver, list func() []api.Connection) *Mount {
	ctx, cancel := context.WithCancel(context.Background())
	m := &Mount{
		dir: filepath.Join(runtime, "files"), edits: filepath.Join(state, "edits"),
		resolver: r, connections: list, ctx: ctx, cancel: cancel,
	}
	if _, err := os.Lstat(m.dir); errors.Is(err, syscall.ENOTCONN) {
		_ = detach(m.dir)
	}
	return m
}

func detach(dir string) error {
	for _, prog := range []string{"fusermount3", "fusermount"} {
		if exe, err := exec.LookPath(prog); err == nil {
			return exec.Command(exe, "-uz", "--", dir).Run()
		}
	}
	return syscall.Unmount(dir, syscall.MNT_DETACH)
}

func (m *Mount) LocalPath(ctx context.Context, l api.Location) (string, error) {
	if !local.ValidPath(l.Path) || l.Peer != nil || l.FS == "" || l.FS == "." ||
		l.FS == ".." || strings.Contains(l.FS, "/") {
		return "", &files.Error{Code: files.Invalid}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil {
		return "", m.ctx.Err()
	}
	if m.server == nil {
		if err := os.MkdirAll(m.dir, 0700); err != nil {
			return "", err
		}
		if err := os.MkdirAll(m.edits, 0700); err != nil {
			return "", err
		}
		ttl := 300 * time.Millisecond
		opts := &fs.Options{
			EntryTimeout: &ttl, AttrTimeout: &ttl, UID: uint32(os.Getuid()), GID: uint32(os.Getgid()),
			MountOptions: fuse.MountOptions{
				Name: "easyfile", FsName: "easyfile", DisableXAttrs: true, DisableReadDirPlus: true,
				MaxWrite: 1 << 20, MaxReadAhead: 1 << 20, ExtraCapabilities: fuse.CAP_ATOMIC_O_TRUNC,
				Logger: log.New(io.Discard, "", 0),
			},
		}
		srv, err := fs.Mount(m.dir, &node{mount: m}, opts)
		if err != nil {
			return "", err
		}
		m.server = srv
	}
	return filepath.Join(local.Encode(m.dir), l.FS, l.Path), nil
}

func (m *Mount) Busy() bool { return m.opened.Load() > 0 }

func (m *Mount) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cancel()
	if m.server != nil {
		if err := m.server.Unmount(); err != nil {
			_ = detach(m.dir)
		}
		m.server = nil
	}
}

func errno(err error) syscall.Errno {
	if err == nil {
		return 0
	}
	if errors.Is(err, syscall.EBUSY) {
		return syscall.EBUSY
	}
	if errors.Is(err, context.Canceled) {
		return syscall.EINTR
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return syscall.ETIMEDOUT
	}
	switch files.CodeOf(err) {
	case files.Invalid:
		return syscall.EINVAL
	case files.NotFound:
		return syscall.ENOENT
	case files.Exists:
		return syscall.EEXIST
	case files.NotEmpty:
		return syscall.ENOTEMPTY
	case files.NoSpace:
		return syscall.ENOSPC
	case files.Denied, files.Unauthorized, files.NeedsCode, files.NeedsPassword:
		return syscall.EACCES
	case files.Unsupported:
		return syscall.ENOTSUP
	case files.Offline:
		return syscall.EHOSTUNREACH
	}
	return syscall.EIO
}
