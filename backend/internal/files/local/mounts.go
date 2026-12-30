package local

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"golang.org/x/sys/unix"
)

type Mount struct {
	Path, Type, Source, Root, Options string
	ID                                uint64
	Kind                              api.PlaceKind
}

func (m Mount) Kernel() bool {
	switch m.Type {
	case "proc", "sysfs", "devtmpfs", "devpts", "cgroup", "cgroup2", "debugfs", "tracefs",
		"securityfs", "configfs", "bpf", "pstore", "mqueue", "hugetlbfs", "fusectl",
		"binfmt_misc", "efivarfs", "selinuxfs", "rpc_pipefs", "nsfs":
		return true
	}
	return false
}

func (f *FS) mounts() []Mount {
	mounts, _ := Mounts(f.MountInfo)
	if f.Storage != nil {
		for _, root := range f.Storage() {
			mounts = append(mounts, Mount{Path: root})
		}
	}
	return mounts
}

func Mounts(file string) ([]Mount, error) {
	if file == "" {
		return nil, nil
	}
	r, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	unescape := strings.NewReplacer("\\040", " ", "\\011", "\t", "\\012", "\n", "\\134", "\\")
	var out []Mount
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		left, right, ok := strings.Cut(scanner.Text(), " - ")
		fields, fs := strings.Fields(left), strings.Fields(right)
		if !ok || len(fields) < 6 || len(fs) < 2 {
			continue
		}
		m := Mount{Path: unescape.Replace(fields[4]), Type: fs[0], Source: unescape.Replace(fs[1]), Root: unescape.Replace(fields[3])}
		if len(fs) > 2 {
			m.Options = fs[2]
		}
		m.ID, _ = strconv.ParseUint(fields[0], 10, 64)
		switch m.Type {
		case "autofs", "nfs", "nfs4", "smb3", "cifs", "fuse.sshfs", "9p", "ceph", "davfs", "fuse.rclone":
			m.Kind = api.Network
		case "squashfs", "erofs":
		default:
			if within(m.Path, "/run/media") || within(m.Path, "/media") {
				m.Kind = api.Removable
			} else if m.Type == "iso9660" && strings.HasPrefix(fs[1], "/dev/loop") {
				break
			} else if strings.HasPrefix(fs[1], "/dev/") || m.Type == "zfs" {
				m.Kind = api.Disk
			}
		}
		out = append(out, m)
	}
	return out, scanner.Err()
}

type mountKey struct{ file string }

// Only the read-only part of a batch may share a mount table.
func (f *FS) WithMountTable(ctx context.Context) context.Context {
	read := sync.OnceValues(func() ([]Mount, error) { return Mounts(f.MountInfo) })
	return context.WithValue(ctx, mountKey{f.MountInfo}, read)
}

func (f *FS) table(ctx context.Context) ([]Mount, error) {
	if read, ok := ctx.Value(mountKey{f.MountInfo}).(func() ([]Mount, error)); ok {
		return read()
	}
	return Mounts(f.MountInfo)
}

func (f *FS) Mounted(path string) (string, error) {
	return f.MountedIn(context.Background(), path)
}

func (f *FS) MountedIn(ctx context.Context, path string) (string, error) {
	var d files.Details
	err := f.FolderMount(ctx, path, &d)
	return d.Mounted, err
}

func (f *FS) FolderMount(ctx context.Context, path string, d *files.Details) error {
	mounts, err := f.table(ctx)
	if err != nil || len(mounts) == 0 {
		return files.Wrap(path, err)
	}
	p := filepath.Clean(Decode(path))
	if d.Real != "" {
		p = Decode(d.Real)
	} else if p != "/" {
		parent, err := filepath.EvalSymlinks(filepath.Dir(p))
		if err != nil {
			return files.Wrap(path, err)
		}
		p = filepath.Join(parent, filepath.Base(p))
	}
	for _, m := range mounts {
		if d.Mounted == "" && within(m.Path, p) {
			d.Mounted = Encode(m.Path)
		}
		if len(m.Path) >= len(d.Mount) && (m.Path == "/" || within(p, m.Path)) {
			d.Mount, d.FSType = m.Path, m.Type
		}
	}
	d.Mount = Encode(d.Mount)
	return nil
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
		if m.Type != "autofs" {
			active[m.Path] = true
		}
		if len(m.Path) > len(homeMount) && within(f.Home, m.Path) {
			homeMount = m.Path
		}
	}
	seen := map[string]bool{"/": true, f.Home: true}
	for _, m := range mounts {
		if m.Kind == "" || seen[m.Path] || systemPath(m.Path) {
			continue
		}
		if m.Type == "autofs" && active[m.Path] || m.Path == "/home" && homeMount == m.Path {
			continue
		}
		out = append(out, api.Place{Path: Encode(m.Path), Kind: m.Kind})
		seen[m.Path] = true
	}
	return out, nil
}

func (f *FS) mountFor(p string, flags int) Mount {
	best := Mount{Path: "/"}
	var stat unix.Statx_t
	unix.Statx(unix.AT_FDCWD, p, flags, unix.STATX_MNT_ID, &stat)
	for _, m := range f.mounts() {
		if stat.Mask&unix.STATX_MNT_ID != 0 && m.ID == stat.Mnt_id {
			return m
		}
		if len(m.Path) >= len(best.Path) && (p == m.Path || strings.HasPrefix(p, m.Path+"/") || m.Path == "/") {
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
		Mount: Encode(m.Path), Type: m.Type,
		Free: int64(stat.Bavail) * int64(stat.Bsize), Total: int64(stat.Blocks) * int64(stat.Bsize),
	}, nil
}
