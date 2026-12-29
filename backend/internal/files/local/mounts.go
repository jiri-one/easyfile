package local

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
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
	mounts, _ := f.readMounts()
	return mounts
}

func (f *FS) readMounts() ([]mount, error) {
	if f.MountInfo == "" {
		return nil, nil
	}
	r, err := os.Open(f.MountInfo)
	if err != nil {
		return nil, err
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
		case "squashfs", "erofs":
		default:
			if within(m.path, "/run/media") || within(m.path, "/media") {
				m.kind = api.Removable
			} else if m.typ == "iso9660" && strings.HasPrefix(fs[1], "/dev/loop") {
				break
			} else if strings.HasPrefix(fs[1], "/dev/") || m.typ == "zfs" {
				m.kind = api.Disk
			}
		}
		out = append(out, m)
	}
	return out, scanner.Err()
}

func (f *FS) Mounted(path string) (string, error) {
	mounts, err := f.readMounts()
	if err != nil || len(mounts) == 0 {
		return "", files.Wrap(path, err)
	}
	p := filepath.Clean(Decode(path))
	if p != "/" {
		parent, err := filepath.EvalSymlinks(filepath.Dir(p))
		if err != nil {
			return "", files.Wrap(path, err)
		}
		p = filepath.Join(parent, filepath.Base(p))
	}
	for _, m := range mounts {
		if within(m.path, p) {
			return Encode(m.path), nil
		}
	}
	return "", nil
}

func (f *FS) checkMounts(path string) error {
	mount, err := f.Mounted(path)
	if mount != "" {
		return &files.Error{Code: files.Mounted, Path: mount}
	}
	return err
}

func within(path, root string) bool {
	return path == root || strings.HasPrefix(path, root+"/")
}

func systemPath(path string) bool {
	if within(path, "/run/media") {
		return false
	}
	for _, base := range []string{
		"/boot", "/proc", "/sys", "/dev", "/run", "/var/lib", "/snap", "/tmp", "/etc", "/usr",
	} {
		if within(path, base) {
			return true
		}
	}
	return false
}

func (f *FS) Places(ctx context.Context) ([]api.Place, error) {
	if f.Storage != nil {
		var places []api.Place
		kind := api.Storage
		for _, root := range f.Storage() {
			places = append(places, api.Place{Path: Encode(root), Kind: kind})
			kind = api.Removable
		}
		return places, nil
	}
	out := []api.Place{{Path: Encode(f.Home), Kind: api.Home}, {Path: "/", Kind: api.Root}}
	mounts := f.mounts()
	active := make(map[string]bool)
	var homeMount string
	for _, m := range mounts {
		if m.typ != "autofs" {
			active[m.path] = true
		}
		if len(m.path) > len(homeMount) && within(f.Home, m.path) {
			homeMount = m.path
		}
	}
	seen := map[string]bool{"/": true, f.Home: true}
	for _, m := range mounts {
		if m.kind == "" || seen[m.path] || systemPath(m.path) {
			continue
		}
		if m.typ == "autofs" && active[m.path] || m.path == "/home" && homeMount == m.path {
			continue
		}
		out = append(out, api.Place{Path: Encode(m.path), Kind: m.kind})
		seen[m.path] = true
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

func (f *FS) Sync(ctx context.Context, path string) error {
	if err := check(path); err != nil {
		return err
	}
	dir, err := os.OpenFile(Decode(path), unix.O_DIRECTORY|unix.O_RDONLY, 0)
	if err != nil {
		return files.Wrap(path, err)
	}
	defer dir.Close()
	return files.Wrap(path, unix.Syncfs(int(dir.Fd())))
}
