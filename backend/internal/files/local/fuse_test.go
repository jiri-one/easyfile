package local

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/iotest"
	"time"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"
	"github.com/jiri-one/easyfile/backend/internal/files"
)

type lateNode struct {
	fs.LoopbackNode
	reported *sync.Map
}

// A failure below FUSE is reported once, and only to fsync.
func (n *lateNode) Fsync(ctx context.Context, f fs.FileHandle, flags uint32) syscall.Errno {
	if name := n.Path(n.Root()); strings.Contains(name, "lost") {
		if _, known := n.reported.LoadOrStore(name, true); !known {
			return syscall.EIO
		}
	}
	if file, ok := f.(fs.FileFsyncer); ok {
		return file.Fsync(ctx, flags)
	}
	return 0
}

func (n *lateNode) Write(ctx context.Context, f fs.FileHandle, data []byte, off int64) (uint32, syscall.Errno) {
	if strings.Contains(n.Path(n.Root()), "slow") {
		time.Sleep(100 * time.Millisecond)
	}
	return f.(fs.FileWriter).Write(ctx, data, off)
}

func (n *lateNode) Unlink(ctx context.Context, name string) syscall.Errno {
	errno := n.LoopbackNode.Unlink(ctx, name)
	if strings.Contains(name, "slow") {
		time.Sleep(300 * time.Millisecond)
	}
	return errno
}

// Shares with squashed users show every file as owned by somebody else.
func squash(a *fuse.Attr) { a.Uid++ }

func (n *lateNode) Getattr(ctx context.Context, f fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	errno := n.LoopbackNode.Getattr(ctx, f, out)
	squash(&out.Attr)
	return errno
}

func (n *lateNode) Lookup(ctx context.Context, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	inode, errno := n.LoopbackNode.Lookup(ctx, name, out)
	squash(&out.Attr)
	return inode, errno
}

func (n *lateNode) Create(ctx context.Context, name string, flags, mode uint32, out *fuse.EntryOut) (*fs.Inode, fs.FileHandle, uint32, syscall.Errno) {
	inode, file, more, errno := n.LoopbackNode.Create(ctx, name, flags, mode, out)
	squash(&out.Attr)
	return inode, file, more, errno
}

func (n *lateNode) Tmpfile(context.Context, uint32, uint32, *fuse.EntryOut) (*fs.Inode, fs.FileHandle, uint32, syscall.Errno) {
	return nil, nil, 0, syscall.EOPNOTSUPP
}

func mountLate(t *testing.T) (below, above string) {
	if _, err := os.Stat("/dev/fuse"); err != nil {
		t.Skip(err)
	}
	below, above = t.TempDir(), t.TempDir()
	reported := new(sync.Map)
	root := &fs.LoopbackRoot{Path: below}
	root.NewNode = func(root *fs.LoopbackRoot, _ *fs.Inode, _ string, _ *syscall.Stat_t) fs.InodeEmbedder {
		return &lateNode{fs.LoopbackNode{RootData: root}, reported}
	}
	root.RootNode = root.NewNode(root, nil, "", nil)
	server, err := fs.Mount(above, root.RootNode, &fs.Options{MountOptions: fuse.MountOptions{ExtraCapabilities: fuse.CAP_WRITEBACK_CACHE}})
	must(t, err)
	t.Cleanup(func() { must(t, server.Unmount()) })
	return below, above
}

func startPart(t *testing.T, name string) (finish func() error) {
	in, out := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- new(FS).Put(context.Background(), name, in, files.PutOptions{Size: 2 << 20, Part: "abc"})
	}()
	_, err := out.Write(make([]byte, 1<<20))
	must(t, err)
	for size := int64(0); size < 1<<20; time.Sleep(time.Millisecond) {
		size, err = new(FS).Partial(t.Context(), name, "abc")
		must(t, err)
	}
	return func() error {
		out.Write(make([]byte, 1<<20))
		out.Close()
		return <-done
	}
}

func TestLostWriteBehindFUSE(t *testing.T) {
	_, above := mountLate(t)
	disk, err := new(FS).OpenDisk(t.Context(), above)
	must(t, err)
	defer disk.Close()
	other, err := new(FS).OpenDisk(t.Context(), above)
	must(t, err)
	defer other.Close()

	name := above + "/lost"
	if err := new(FS).Put(t.Context(), name, strings.NewReader("photo"), files.PutOptions{Size: 5}); !errors.Is(err, syscall.EIO) {
		t.Fatal(err)
	}
	if _, err := os.Stat(name); !os.IsNotExist(err) {
		t.Fatal("published a damaged file", err)
	}
	must(t, disk.Flush(t.Context()))

	finish := startPart(t, above+"/lost film")
	for _, d := range []files.Disk{disk, other} {
		if err := d.Flush(t.Context()); !errors.Is(err, syscall.EIO) {
			t.Error("a flush confirmed a damaged part:", err)
		}
	}
	if err := finish(); !errors.Is(err, syscall.EIO) {
		t.Error("the writer missed the failure:", err)
	}
}

func TestInterruptedPartBehindFUSE(t *testing.T) {
	_, above := mountLate(t)
	disk, err := new(FS).OpenDisk(t.Context(), above)
	must(t, err)
	defer disk.Close()
	for name, kept := range map[string]int64{"/film": 1 << 20, "/lost film": 0} {
		half := io.MultiReader(bytes.NewReader(make([]byte, 1<<20)), iotest.ErrReader(syscall.ECONNRESET))
		err := new(FS).Put(t.Context(), above+name, half, files.PutOptions{Size: 2 << 20, Part: "abc"})
		if !errors.Is(err, syscall.ECONNRESET) {
			t.Fatal(err)
		}
		must(t, disk.Flush(t.Context()))
		size, err := new(FS).Partial(t.Context(), above+name, "abc")
		must(t, err)
		if size != kept {
			t.Errorf("%s: the next attempt goes on from %d, not %d", name, size, kept)
		}
	}
}

func TestFlushWhileAPartIsDroppedBehindFUSE(t *testing.T) {
	below, above := mountLate(t)
	half := io.MultiReader(bytes.NewReader(make([]byte, 1<<20)), iotest.ErrReader(syscall.ECONNRESET))
	if err := new(FS).Put(t.Context(), above+"/slow", half, files.PutOptions{Size: 2 << 20, Part: "abc"}); !errors.Is(err, syscall.ECONNRESET) {
		t.Fatal(err)
	}
	disk, err := new(FS).OpenDisk(t.Context(), above)
	must(t, err)
	defer disk.Close()
	part, err := partName(below+"/slow", "abc")
	must(t, err)
	dropped := make(chan error, 1)
	go func() { dropped <- new(FS).DropPartial(context.Background(), above+"/slow", "abc") }()
	for ; err == nil && len(dropped) == 0; _, err = os.Stat(part) {
	}
	err = disk.Flush(t.Context())
	must(t, <-dropped)
	must(t, err)
}

func TestFlushWaitsForPartsBehindFUSE(t *testing.T) {
	below, above := mountLate(t)
	disk, err := new(FS).OpenDisk(t.Context(), above)
	must(t, err)
	defer disk.Close()
	finish := startPart(t, above+"/slow")
	must(t, disk.Flush(t.Context()))
	size, err := new(FS).Partial(t.Context(), below+"/slow", "abc")
	must(t, err)
	if size != 1<<20 {
		t.Error("confirmed 1 MiB, but the disk has", size)
	}
	must(t, finish())
}

func TestManyChecksOfOnePart(t *testing.T) {
	_, above := mountLate(t)
	finish := startPart(t, above+"/film")
	var checks sync.WaitGroup
	for range 8 {
		checks.Go(func() {
			for range 50 {
				if _, err := new(FS).Partial(t.Context(), above+"/film", "abc"); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	checks.Wait()
	must(t, finish())
}
