package search

import (
	"errors"
	"io"
	"os"
	"path"

	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"golang.org/x/sys/unix"
)

type ancestor struct {
	info   os.FileInfo
	parent *ancestor
}

func openDirectory(name string) (*os.File, error) {
	return os.OpenFile(name, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
}

func (s *scan) walk(dir *os.File, folder string, parent *ancestor) {
	defer dir.Close()
	info, err := dir.Stat()
	if err != nil {
		s.unreadable.Add(1)
		return
	}
	for a := parent; a != nil; a = a.parent {
		if os.SameFile(a.info, info) {
			return
		}
	}
	here := &ancestor{info, parent}
	var count int64
	defer func() { s.files.Add(count) }()
	for s.ctx.Err() == nil {
		batch, err := dir.ReadDir(256)
		for _, item := range batch {
			if s.ctx.Err() != nil {
				return
			}
			kind := entryKind(item.Type())
			if kind == files.File {
				count++
			}
			name := local.Encode(item.Name())
			match, descend := s.selectName(name, kind)
			if !match && !descend {
				continue
			}
			p := path.Join(folder, name)
			if kind == files.Dir && !s.canEnter(p) {
				continue
			}
			if match {
				e, err := entry(dir, item, name)
				if err != nil {
					s.unreadable.Add(1)
				} else {
					s.found(p, e, func() (io.ReadCloser, error) {
						return openRegular(dir, item.Name())
					})
				}
			}
			if descend {
				child, err := openAt(dir, item.Name(), unix.O_DIRECTORY)
				if err != nil {
					s.unreadable.Add(1)
					continue
				}
				s.run(func() { s.walk(child, p, here) })
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				s.unreadable.Add(1)
			}
			return
		}
	}
}

func openAt(dir *os.File, name string, flags int) (*os.File, error) {
	fd, err := unix.Openat(int(dir.Fd()), name, flags|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), dir.Name()+"/"+name), nil
}

func openRegular(dir *os.File, name string) (*os.File, error) {
	file, err := openAt(dir, name, unix.O_RDONLY)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errors.ErrUnsupported
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func entryKind(mode os.FileMode) files.Kind {
	switch {
	case mode.IsDir():
		return files.Dir
	case mode.IsRegular():
		return files.File
	case mode&os.ModeSymlink != 0:
		return files.Link
	default:
		return files.Other
	}
}

func entry(dir *os.File, item os.DirEntry, name string) (files.Entry, error) {
	var st unix.Stat_t
	fd := int(dir.Fd())
	if err := unix.Fstatat(fd, item.Name(), &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return files.Entry{}, err
	}
	e := files.Entry{
		Name: name, Kind: entryKind(item.Type()), Size: st.Size, Modified: st.Mtim.Nano(),
		Mode: uint32(st.Mode) & 0777,
	}
	if e.Kind == files.Link {
		buf := make([]byte, max(4096, st.Size+1))
		n, err := unix.Readlinkat(fd, item.Name(), buf)
		if err != nil {
			return e, err
		}
		e.Target = local.Encode(string(buf[:n]))
	}
	return e, nil
}
