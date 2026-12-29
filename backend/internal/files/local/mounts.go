package local

import (
	"bufio"
	"context"
	"os"
	"strconv"
	"strings"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"golang.org/x/sys/unix"
)

type mount struct {
	path, typ string
	id        uint64
	kind      api.PlaceKind
}

func (f *FS) mounts() []mount {
	if f.MountInfo == "" {
		return nil
	}
	r, err := os.Open(f.MountInfo)
	if err != nil {
		return nil
	}
	defer r.Close()
	unescape := strings.NewReplacer("\\040", " ", "\\011", "\t", "\\012", "\n", "\\134", "\\")
	var out []mount
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		left, right, ok := strings.Cut(scanner.Text(), " - ")
		fields, fs := strings.Fields(left), strings.Fields(right)
		if !ok || len(fields) < 6 || len(fs) < 2 {
			continue
		}
		m := mount{path: unescape.Replace(fields[4]), typ: fs[0]}
		m.id, _ = strconv.ParseUint(fields[0], 10, 64)
		switch m.typ {
		case "autofs", "nfs", "nfs4", "smb3", "cifs", "fuse.sshfs", "9p", "ceph", "davfs", "fuse.rclone":
			m.kind = api.Network
		default:
			if strings.HasPrefix(m.path, "/run/media/") || strings.HasPrefix(m.path, "/media/") {
				m.kind = api.Removable
			} else if strings.HasPrefix(fs[1], "/dev/") && !strings.HasPrefix(m.path, "/proc/") &&
				!strings.HasPrefix(m.path, "/sys/") && !strings.HasPrefix(m.path, "/dev/") {
				m.kind = api.Disk
			}
		}
		out = append(out, m)
	}
	return out
}

func (f *FS) Places(ctx context.Context) ([]api.Place, error) {
	if len(f.Storage) > 0 {
		places := make([]api.Place, len(f.Storage))
		for i, root := range f.Storage {
			places[i] = api.Place{Path: Encode(root), Kind: api.Storage}
		}
		return places, nil
	}
	out := []api.Place{{Path: Encode(f.Home), Kind: api.Home}, {Path: "/", Kind: api.Root}}
	seen := map[string]bool{"/": true, f.Home: true}
	for _, m := range f.mounts() {
		if m.kind != "" && !seen[m.path] {
			out = append(out, api.Place{Path: Encode(m.path), Kind: m.kind})
			seen[m.path] = true
		}
	}
	return out, nil
}

func (f *FS) mountFor(p string, flags int) mount {
	best := mount{path: "/"}
	var stat unix.Statx_t
	unix.Statx(unix.AT_FDCWD, p, flags, unix.STATX_MNT_ID, &stat)
	for _, m := range f.mounts() {
		if stat.Mask&unix.STATX_MNT_ID != 0 && m.id == stat.Mnt_id {
			return m
		}
		if len(m.path) >= len(best.path) && (p == m.path || strings.HasPrefix(p, m.path+"/") || m.path == "/") {
			best = m
		}
	}
	return best
}

func (f *FS) Space(ctx context.Context, path string) (files.Space, error) {
	if err := check(path); err != nil {
		return files.Space{}, err
	}
	p := Decode(path)
	var stat unix.Statfs_t
	if err := unix.Statfs(p, &stat); err != nil {
		return files.Space{}, files.Wrap(path, err)
	}
	m := f.mountFor(p, 0)
	return files.Space{
		Mount: Encode(m.path), Type: m.typ,
		Free: int64(stat.Bavail) * int64(stat.Bsize), Total: int64(stat.Blocks) * int64(stat.Bsize),
	}, nil
}
