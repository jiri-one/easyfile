package local

import (
	"context"
	"io"
	"os"
	"sync"

	"golang.org/x/sys/unix"
)

const (
	blockSize       = 1 << 20
	writers         = 8
	writeWindow     = writers * blockSize
	blocksPerDevice = 2 * writers
	maxBlocks       = 4 * blocksPerDevice
)

// Synchronous tells that files reach the disk one by one, so more writers finish sooner.
func Synchronous(path string) bool {
	var st unix.Stat_t
	var fs unix.Statfs_t
	name := Decode(path)
	if unix.Statfs(name, &fs) != nil {
		return false
	}
	if fs.Flags&unix.ST_SYNCHRONOUS == 0 {
		return unix.Stat(name, &st) == nil && hidesDisk(uint64(st.Dev), uint32(fs.Type))
	}
	parallel, _ := synchronous(uint32(fs.Type))
	return parallel
}

func synchronous(magic uint32) (parallel, clone bool) {
	switch magic {
	case unix.NFS_SUPER_MAGIC, unix.CIFS_SUPER_MAGIC, unix.SMB_SUPER_MAGIC, unix.SMB2_SUPER_MAGIC:
		return false, false
	case unix.BTRFS_SUPER_MAGIC, unix.XFS_SUPER_MAGIC:
		return true, true
	}
	return true, false
}

var noClone sync.Map

func deviceOf(out *os.File) (uint64, error) {
	var st unix.Stat_t
	err := unix.Fstat(int(out.Fd()), &st)
	return uint64(st.Dev), err
}

func tryClone(in, out *os.File) (bool, error) {
	dev, err := deviceOf(out)
	if err != nil {
		return false, err
	}
	if _, refused := noClone.Load(dev); refused {
		return false, nil
	}
	err = unix.IoctlFileClone(int(out.Fd()), int(in.Fd()))
	switch err {
	case nil:
		return true, nil
	case unix.EOPNOTSUPP, unix.ENOTTY, unix.ENOSYS:
		noClone.Store(dev, true)
	case unix.EXDEV, unix.EINVAL, unix.EPERM, unix.EACCES, unix.EINTR:
		// Different disks or incompatible file attributes only affect this pair.
	default:
		return false, err
	}
	return false, nil
}

type block [blockSize]byte

// A cancelled job can still have writes stuck in the kernel.
var blocks = struct {
	sync.Mutex
	used   map[uint64]int
	active int
	free   []*block
	wake   chan struct{}
}{used: make(map[uint64]int)}

func takeBlock(ctx context.Context, dev uint64) *block {
	blocks.Lock()
	for blocks.active == maxBlocks || blocks.used[dev] == blocksPerDevice {
		if blocks.wake == nil {
			blocks.wake = make(chan struct{})
		}
		wake := blocks.wake
		blocks.Unlock()
		select {
		case <-ctx.Done():
			return nil
		case <-wake:
		}
		blocks.Lock()
	}
	blocks.used[dev]++
	blocks.active++
	if n := len(blocks.free); n > 0 {
		b := blocks.free[n-1]
		blocks.free = blocks.free[:n-1]
		blocks.Unlock()
		return b
	}
	blocks.Unlock()
	return new(block)
}

func releaseBlock(dev uint64, b *block) {
	blocks.Lock()
	defer blocks.Unlock()
	blocks.free = append(blocks.free, b)
	blocks.active--
	blocks.used[dev]--
	if blocks.used[dev] == 0 {
		delete(blocks.used, dev)
	}
	if blocks.wake != nil {
		close(blocks.wake)
		blocks.wake = nil
	}
}

func copyBlock(ctx context.Context, in io.ReaderAt, out io.WriterAt, dev uint64, start, size int64) error {
	b := takeBlock(ctx, dev)
	if b == nil {
		return ctx.Err()
	}
	defer releaseBlock(dev, b)
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := in.ReadAt(b[:size], start); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := out.WriteAt(b[:size], start)
	return err
}

func copySynchronous(ctx context.Context, in io.ReaderAt, out io.WriterAt, dev uint64, start, size int64, advance func(int64) error) error {
	if size <= blockSize {
		if err := copyBlock(ctx, in, out, dev, start, size); err != nil {
			return err
		}
		return advance(size)
	}
	ctx, cancel := context.WithCancelCause(ctx)
	var workers sync.WaitGroup
	defer workers.Wait()
	defer cancel(nil)

	// Receiving in order bounds the tail that may need repair after a crash.
	count := (size-1)/blockSize + 1
	var ready [writers]chan int64
	for i := range min(count, writers) {
		done := make(chan int64)
		ready[i] = done
		workers.Go(func() {
			for j := i; j < count; j += writers {
				offset := j * blockSize
				n := min(size-offset, blockSize)
				if err := copyBlock(ctx, in, out, dev, start+offset, n); err != nil {
					cancel(err)
					return
				}
				select {
				case done <- n:
				case <-ctx.Done():
					return
				}
			}
		})
	}
	for i := range count {
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case n := <-ready[i%writers]:
			if err := advance(n); err != nil {
				return err
			}
		}
	}
	return nil
}
