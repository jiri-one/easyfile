package local

import (
	"os"

	"golang.org/x/sys/unix"
)

const writeStep = 8 << 20

type writeback struct {
	sent, waited int64
	disabled     bool
}

func (w *writeback) advance(out *os.File, end int64) error {
	if w.disabled || end-w.sent < writeStep {
		return nil
	}
	fd := int(out.Fd())
	if err := unix.SyncFileRange(fd, w.sent, end-w.sent, unix.SYNC_FILE_RANGE_WRITE); err != nil {
		switch err {
		case unix.EINVAL, unix.ENOSYS, unix.ENOTSUP, unix.EPERM, unix.EINTR:
			w.disabled = true
			return nil
		}
		return err
	}
	w.sent = end
	// Bound how far progress can run ahead of a slow disk.
	if behind := end - (64 << 20); behind > w.waited {
		if err := unix.SyncFileRange(fd, w.waited, behind-w.waited, unix.SYNC_FILE_RANGE_WRITE_AND_WAIT); err != nil {
			return err
		}
		w.waited = behind
	}
	return nil
}
