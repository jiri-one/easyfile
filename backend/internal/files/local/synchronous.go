package local

import (
	"context"
	"io"
	"os"
	"sync"

	"golang.org/x/sys/unix"
)

const (
	blockSize   = 1 << 20
	writers     = 8
	writeWindow = writers * blockSize
)

func Synchronous(path string) bool {
	var st unix.Statfs_t
	if unix.Statfs(Decode(path), &st) != nil || st.Flags&unix.ST_SYNCHRONOUS == 0 {
		return false
	}
	parallel, _ := synchronous(uint32(st.Type))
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

func tryClone(in, out *os.File) (bool, error) {
	var st unix.Stat_t
	if err := unix.Fstat(int(out.Fd()), &st); err != nil {
		return false, err
	}
	if _, refused := noClone.Load(st.Dev); refused {
		return false, nil
	}
	err := unix.IoctlFileClone(int(out.Fd()), int(in.Fd()))
	switch err {
	case nil:
		return true, nil
	case unix.EOPNOTSUPP, unix.ENOTTY, unix.ENOSYS:
		noClone.Store(st.Dev, true)
	case unix.EXDEV, unix.EINVAL, unix.EPERM, unix.EACCES, unix.EINTR:
		// Different disks or incompatible file attributes only affect this pair.
	default:
		return false, err
	}
	return false, nil
}

// Eight files in flight would otherwise reserve 64 MiB.
var blocks = func() chan *[blockSize]byte {
	q := make(chan *[blockSize]byte, 16)
	for range cap(q) {
		q <- nil
	}
	return q
}()

func takeBlock(ctx context.Context) *[blockSize]byte {
	select {
	case <-ctx.Done():
		return nil
	case b := <-blocks:
		if b == nil {
			b = new([blockSize]byte)
		}
		return b
	}
}

func copyBlock(ctx context.Context, in io.ReaderAt, out io.WriterAt, start, size int64) error {
	b := takeBlock(ctx)
	if b == nil {
		return ctx.Err()
	}
	defer func() { blocks <- b }()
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

func copySynchronous(ctx context.Context, in io.ReaderAt, out io.WriterAt, start, size int64, advance func(int64) error) error {
	if size <= blockSize {
		if err := copyBlock(ctx, in, out, start, size); err != nil {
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
				if err := copyBlock(ctx, in, out, start+offset, n); err != nil {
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
