package local

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"golang.org/x/sys/unix"
)

func ProbeMount(ctx context.Context, folder string) error {
	// A hard NFS mount can block statfs beyond the lifetime of a goroutine.
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "stat", "-f", folder).Run()
}

func (f *FS) ListCompare(ctx context.Context, dir string) ([]files.Entry, error) {
	skip, err := f.ComparisonSkips(ctx, dir)
	if err != nil {
		return nil, err
	}
	return f.list(ctx, dir, unix.O_NOFOLLOW, skip)
}

func (f *FS) ComparisonSkips(ctx context.Context, dir string) (map[string]bool, error) {
	table, err := f.table(ctx)
	if err != nil {
		return nil, files.Wrap(dir, err)
	}
	folder := Decode(dir)
	skip := make(map[string]bool)
	var here Mount
	for _, m := range table {
		if m.Path == folder {
			here = m
		} else if filepath.Dir(m.Path) == folder {
			skip[filepath.Base(m.Path)] = m.Kernel()
		}
	}
	if here.Kernel() || here.Type == "autofs" || here.Kind == api.Network && ProbeMount(ctx, folder) != nil {
		return nil, &files.Error{Code: files.Denied, Path: dir, Err: errors.New("mount unavailable")}
	}
	if folder == f.DataDir {
		skip["Trash"] = true
	}
	return skip, nil
}
