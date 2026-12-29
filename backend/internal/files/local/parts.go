package local

import (
	"errors"
	"os"
	"sync"
	"syscall"

	"github.com/jiri-one/easyfile/backend/internal/files"
	"golang.org/x/sys/unix"
)

type partKey struct{ device, inode uint64 }

type activePart struct {
	key     partKey
	mu      sync.Mutex
	file    *os.File
	failure error
}

var activeParts sync.Map

func lockPart(out *os.File) (*activePart, error) {
	info, err := out.Stat()
	if err != nil {
		return nil, err
	}
	st := info.Sys().(*syscall.Stat_t)
	p := &activePart{key: partKey{uint64(st.Dev), st.Ino}, file: out}
	if _, busy := activeParts.LoadOrStore(p.key, p); busy {
		return nil, &files.Error{Code: files.Offline, Err: unix.EBUSY}
	}
	err = unix.Flock(int(out.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if err != nil && !errors.Is(err, unix.ENOSYS) && !errors.Is(err, unix.ENOTSUP) {
		p.unlock()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, &files.Error{Code: files.Offline, Err: err}
		}
		return nil, err
	}
	return p, nil
}

func (p *activePart) unlock() {
	activeParts.CompareAndDelete(p.key, p)
	p.forget()
}

func (p *activePart) forget() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.file = nil
}

// The kernel reports a lost write once, but both the writer and every flush need it.
func (p *activePart) sync(needed bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if needed && p.failure == nil && p.file != nil {
		p.failure = p.file.Sync()
	}
	return p.failure
}

func syncParts(device uint64) (err error) {
	activeParts.Range(func(key, part any) bool {
		if key.(partKey).device == device {
			err = part.(*activePart).sync(true)
		}
		return err == nil
	})
	return err
}
