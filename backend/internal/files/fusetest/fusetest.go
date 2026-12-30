package fusetest

import (
	"context"
	"os"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"
)

func Mount(t *testing.T, capabilities uint64, node func(*fs.LoopbackRoot) fs.InodeEmbedder) (below, above string) {
	t.Helper()
	if _, err := os.Stat("/dev/fuse"); err != nil {
		t.Skip(err)
	}
	below, above = t.TempDir(), t.TempDir()
	root := &fs.LoopbackRoot{Path: below}
	root.NewNode = func(root *fs.LoopbackRoot, _ *fs.Inode, _ string, _ *syscall.Stat_t) fs.InodeEmbedder {
		return node(root)
	}
	root.RootNode = root.NewNode(root, nil, "", nil)
	server, err := fs.Mount(above, root.RootNode, &fs.Options{MountOptions: fuse.MountOptions{ExtraCapabilities: capabilities}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := server.Unmount(); err != nil {
			t.Error(err)
		}
	})
	return below, above
}

type cardNode struct {
	fs.LoopbackNode
	exact atomic.Pointer[time.Time]
}

// Card imitates a FAT card in a phone. A file whose time was set shows it exactly until somebody reads the file.
// In Android 11 the kernel remembers it even longer.
func Card(t *testing.T, android int) (below, card string) {
	var capabilities uint64
	if android < 12 {
		capabilities = fuse.CAP_WRITEBACK_CACHE
	}
	return Mount(t, capabilities, func(root *fs.LoopbackRoot) fs.InodeEmbedder {
		return &cardNode{LoopbackNode: fs.LoopbackNode{RootData: root}}
	})
}

func kept(seconds uint64) uint64 {
	const from1980 = 315532800
	return max(seconds, from1980) &^ 1
}

func (n *cardNode) show(a *fuse.Attr) {
	if exact := n.exact.Load(); exact != nil {
		a.Mtime, a.Mtimensec = uint64(exact.Unix()), uint32(exact.Nanosecond())
	} else {
		a.Mtime, a.Mtimensec, a.Ctimensec = kept(a.Mtime), 0, 0
	}
}

func (n *cardNode) Statfs(ctx context.Context, out *fuse.StatfsOut) syscall.Errno {
	errno := n.LoopbackNode.Statfs(ctx, out)
	out.Files = 0
	return errno
}

func (n *cardNode) Lookup(ctx context.Context, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	inode, errno := n.LoopbackNode.Lookup(ctx, name, out)
	if errno == 0 {
		inode.Operations().(*cardNode).show(&out.Attr)
	}
	return inode, errno
}

func (n *cardNode) Getattr(ctx context.Context, f fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	errno := n.LoopbackNode.Getattr(ctx, f, out)
	n.show(&out.Attr)
	return errno
}

func (n *cardNode) Setattr(ctx context.Context, f fs.FileHandle, in *fuse.SetAttrIn, out *fuse.AttrOut) syscall.Errno {
	if exact, set := in.GetMTime(); set {
		n.exact.Store(&exact)
		in.Mtime, in.Mtimensec = kept(in.Mtime), 0
	}
	errno := n.LoopbackNode.Setattr(ctx, f, in, out)
	n.show(&out.Attr)
	return errno
}

func (n *cardNode) Open(ctx context.Context, flags uint32) (fs.FileHandle, uint32, syscall.Errno) {
	file, _, errno := n.LoopbackNode.Open(ctx, flags)
	return file, fuse.FOPEN_DIRECT_IO, errno
}

func (n *cardNode) Create(ctx context.Context, name string, flags, mode uint32, out *fuse.EntryOut) (*fs.Inode, fs.FileHandle, uint32, syscall.Errno) {
	inode, file, _, errno := n.LoopbackNode.Create(ctx, name, flags, mode, out)
	return inode, file, fuse.FOPEN_DIRECT_IO, errno
}

func (n *cardNode) Tmpfile(context.Context, uint32, uint32, *fuse.EntryOut) (*fs.Inode, fs.FileHandle, uint32, syscall.Errno) {
	return nil, nil, 0, syscall.EOPNOTSUPP
}

func (n *cardNode) Read(ctx context.Context, f fs.FileHandle, dest []byte, off int64) (fuse.ReadResult, syscall.Errno) {
	n.exact.Store(nil)
	return f.(fs.FileReader).Read(ctx, dest, off)
}
