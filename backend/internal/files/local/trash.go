package local

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"golang.org/x/sys/unix"
)

const dateTime = "2006-01-02T15:04:05"

type bin struct {
	dir, root       string
	android, shared bool
}

func (f *FS) homeBin() bin {
	if f.DataDir == "" {
		return bin{}
	}
	return bin{dir: filepath.Join(f.DataDir, "Trash")}
}

func diskBins(root string) []bin {
	uid := strconv.Itoa(os.Getuid())
	shared := filepath.Join(root, ".Trash")
	return []bin{
		{dir: filepath.Join(shared, uid), root: root, shared: true},
		{dir: shared + "-" + uid, root: root},
	}
}

func storageBin(root string) bin {
	return bin{dir: filepath.Join(root, ".Trash-easyfile"), root: root, android: true}
}

func (m mount) canTrash() bool {
	switch m.typ {
	case "", "autofs", "fuse.easyfile", "proc", "sysfs", "devtmpfs", "devpts", "cgroup", "cgroup2",
		"debugfs", "tracefs", "securityfs", "configfs", "fusectl", "mqueue", "hugetlbfs", "bpf",
		"pstore", "efivarfs", "binfmt_misc", "nsfs", "rpc_pipefs", "selinuxfs":
		return false
	}
	return !strings.HasPrefix(m.path, "/proc/") && !strings.HasPrefix(m.path, "/sys/")
}

func (f *FS) bins() []bin {
	var bins []bin
	if len(f.Storage) > 0 {
		for _, root := range f.Storage {
			bins = append(bins, storageBin(root))
		}
		return bins
	}
	if b := f.homeBin(); b.dir != "" {
		bins = append(bins, b)
	}
	seen := map[string]bool{}
	for _, m := range f.mounts() {
		if m.canTrash() && !seen[m.path] {
			seen[m.path] = true
			bins = append(bins, diskBins(m.path)...)
		}
	}
	return bins
}

func (b bin) ready(create bool) bool {
	if b.dir == "" {
		return false
	}
	if b.shared {
		info, err := os.Lstat(filepath.Dir(b.dir))
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSticky == 0 {
			return false
		}
	}
	for _, p := range []string{b.dir, b.dir + "/files", b.dir + "/info"} {
		if create {
			if err := os.Mkdir(p, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return false
			}
		}
		info, err := os.Lstat(p)
		if err != nil || !info.IsDir() {
			return false
		}
		if b.android {
			continue
		}
		if int(info.Sys().(*syscall.Stat_t).Uid) != os.Getuid() {
			if checkOwner(p, info) != nil {
				return false
			}
		} else if info.Mode().Perm()&0077 != 0 {
			return false
		}
	}
	return true
}

func (f *FS) trashFor(p string) bin {
	if len(f.Storage) > 0 {
		var root string
		for _, r := range f.Storage {
			if len(r) > len(root) && strings.HasPrefix(p, r+"/") {
				root = r
			}
		}
		if root != "" {
			return storageBin(root)
		}
		return bin{}
	}
	if SameDevice(p, f.Home) {
		if f.DataDir != "" {
			os.MkdirAll(f.DataDir, 0700)
		}
		return f.homeBin()
	}
	m := f.mountFor(p, unix.AT_SYMLINK_NOFOLLOW)
	if !m.canTrash() || p == m.path {
		return bin{}
	}
	for _, b := range diskBins(m.path) {
		if b.ready(true) {
			return b
		}
	}
	return bin{}
}

func (b bin) id(name, token string, info os.FileInfo) string {
	st := info.Sys().(*syscall.Stat_t)
	id := fmt.Sprintf("%s\x00%s\x00%x-%x-%s", b.dir, name, st.Ino, info.ModTime().UnixNano(), token)
	return base64.RawURLEncoding.EncodeToString([]byte(id))
}

func (f *FS) Trash(ctx context.Context, path string) (string, error) {
	if err := check(path); err != nil {
		return "", err
	}
	p := Decode(path)
	info, err := os.Lstat(p)
	if err != nil {
		return "", files.Wrap(path, err)
	}
	if info.IsDir() {
		if err := f.checkMounts(path); err != nil {
			return "", err
		}
	}
	b := f.trashFor(p)
	if !b.ready(true) || p == b.dir || strings.HasPrefix(p, b.dir+"/") || strings.HasPrefix(b.dir, p+"/") {
		return "", &files.Error{Code: files.NoTrash, Path: path}
	}
	original := p
	if b.root != "" {
		rel, err := filepath.Rel(b.root, p)
		if err != nil || !filepath.IsLocal(rel) {
			return "", files.Wrap(path, os.ErrInvalid)
		}
		original = rel
	}
	escaped := strings.ReplaceAll(url.PathEscape(original), "%2F", "/")
	base := filepath.Base(p)
	for i := 0; ; i++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		suffix := ""
		if i != 0 {
			suffix = "." + strconv.Itoa(i)
		}
		name := base[:min(len(base), 255-len(".trashinfo")-len(suffix))] + suffix
		meta := b.dir + "/info/" + name + ".trashinfo"
		out, err := os.OpenFile(meta, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", files.Wrap(path, err)
		}
		token := rand.Text()
		_, err = fmt.Fprintf(out, "[Trash Info]\nPath=%s\nDeletionDate=%s\nX-EasyFile-ID=%s\n",
			escaped, time.Now().Format(dateTime), token)
		if err == nil {
			err = out.Sync()
		}
		var stamp os.FileInfo
		if err == nil {
			stamp, err = out.Stat()
		}
		if e := out.Close(); err == nil {
			err = e
		}
		if err == nil {
			err = syncDir(meta)
		}
		if err == nil {
			err = rename(p, b.dir+"/files/"+name, false)
		}
		if err == nil {
			return b.id(name, token, stamp), nil
		}
		os.Remove(meta)
		if !errors.Is(err, os.ErrExist) {
			return "", files.Wrap(path, err)
		}
	}
}

func (b bin) item(name string) (api.Trashed, error) {
	var item api.Trashed
	meta := b.dir + "/info/" + name + ".trashinfo"
	in, err := os.OpenFile(meta, syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return item, err
	}
	defer in.Close()
	stamp, err := in.Stat()
	if err != nil {
		return item, err
	}
	var token string
	data, err := io.ReadAll(io.LimitReader(in, 64<<10))
	if err != nil {
		return item, err
	}
	lines := strings.Split(string(data), "\n")
	if strings.TrimSpace(lines[0]) != "[Trash Info]" {
		return item, os.ErrInvalid
	}
	for _, line := range lines[1:] {
		key, value, _ := strings.Cut(strings.TrimSuffix(line, "\r"), "=")
		switch key {
		case "X-EasyFile-ID":
			token = value
		case "Path":
			p, err := url.PathUnescape(value)
			if err != nil || p == "" || strings.ContainsRune(p, 0) || filepath.Clean(p) != p {
				return item, os.ErrInvalid
			}
			if !filepath.IsAbs(p) {
				if b.root == "" || !filepath.IsLocal(p) || p == "." {
					return item, os.ErrInvalid
				}
				p = filepath.Join(b.root, p)
			}
			item.Path = Encode(p)
			item.Name = Encode(filepath.Base(p))
		case "DeletionDate":
			date, err := time.ParseInLocation(dateTime, value, time.Local)
			if err != nil {
				return item, err
			}
			item.Deleted = date.UnixNano()
		}
	}
	if item.Path == "" {
		return item, os.ErrInvalid
	}
	i, err := os.Lstat(b.dir + "/files/" + name)
	if err != nil {
		return item, err
	}
	item.Size = i.Size()
	item.Kind = kind(i.Mode())
	item.ID = b.id(name, token, stamp)
	return item, nil
}

type trashProbe struct {
	done     chan struct{}
	deadline time.Time
	items    []api.Trashed
	err      error
}

// A syscall on a dead mount can outlive its request indefinitely.
func (f *FS) probe(root string, bins []bin) *trashProbe {
	p := &trashProbe{done: make(chan struct{}), deadline: time.Now().Add(2 * time.Second)}
	if active, ok := f.trashProbes.LoadOrStore(root, p); ok {
		return active.(*trashProbe)
	}
	go func() {
		defer f.trashProbes.Delete(root)
		defer close(p.done)
		p.items, p.err = readTrash(bins, p.deadline)
	}()
	return p
}

func (f *FS) ListTrash(ctx context.Context) ([]api.Trashed, error) {
	groups := map[string][]bin{}
	for _, b := range f.bins() {
		groups[b.root] = append(groups[b.root], b)
	}
	probes := make([]*trashProbe, 0, len(groups))
	for root, bins := range groups {
		probes = append(probes, f.probe(root, bins))
	}
	out := []api.Trashed{}
	for _, p := range probes {
		select {
		case <-p.done:
		default:
			if time.Now().After(p.deadline) {
				continue
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Until(p.deadline)):
				continue
			case <-p.done:
			}
		}
		if p.err != nil {
			return nil, p.err
		}
		out = append(out, p.items...)
	}
	return out, ctx.Err()
}

func readTrash(bins []bin, deadline time.Time) ([]api.Trashed, error) {
	var out []api.Trashed
	for _, b := range bins {
		if !b.ready(false) {
			continue
		}
		entries, err := os.ReadDir(b.dir + "/info")
		if err != nil {
			return nil, files.Wrap(Encode(b.dir), err)
		}
		for _, info := range entries {
			if time.Now().After(deadline) {
				return out, nil
			}
			name, ok := strings.CutSuffix(info.Name(), ".trashinfo")
			if !ok || name == "" || name == "." || name == ".." {
				continue
			}
			if v, err := b.item(name); err == nil {
				out = append(out, v)
			}
		}
	}
	return out, nil
}

func (f *FS) changeTrash(ctx context.Context, ids []string, restore bool) error {
	byDir := make(map[string]bin)
	for _, b := range f.bins() {
		byDir[b.dir] = b
	}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := base64.RawURLEncoding.DecodeString(id)
		dir, rest, _ := strings.Cut(string(data), "\x00")
		name, _, ok := strings.Cut(rest, "\x00")
		if err != nil || !ok || name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
			return &files.Error{Code: files.Invalid}
		}
		b, ok := byDir[dir]
		if !ok || !b.ready(false) {
			return &files.Error{Code: files.NotFound}
		}
		item, err := b.item(name)
		if err != nil {
			return files.Wrap("", err)
		}
		if item.ID != id {
			return &files.Error{Code: files.NotFound}
		}
		p := b.dir + "/files/" + name
		if item.Kind == files.Dir {
			if err := f.checkMounts(Encode(p)); err != nil {
				return err
			}
		}
		if restore {
			target := Decode(item.Path)
			err = os.MkdirAll(filepath.Dir(target), 0700)
			if err == nil {
				err = rename(p, target, false)
			}
		} else {
			err = os.RemoveAll(p)
		}
		if err != nil {
			return files.Wrap(item.Path, err)
		}
		if err := os.Remove(b.dir + "/info/" + name + ".trashinfo"); err != nil {
			return files.Wrap(item.Path, err)
		}
	}
	return nil
}

func (f *FS) Restore(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return &files.Error{Code: files.Invalid}
	}
	return f.changeTrash(ctx, ids, true)
}

func (f *FS) DeleteTrash(ctx context.Context, ids []string) error {
	if ids == nil {
		all, err := f.ListTrash(ctx)
		if err != nil {
			return err
		}
		for _, i := range all {
			ids = append(ids, i.ID)
		}
	}
	return f.changeTrash(ctx, ids, false)
}
