package local

import (
	"context"
	"errors"
	"io"
	"os"
	"os/user"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/fusetest"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func TestNamesLinksAndPermissions(t *testing.T) {
	f := &FS{}
	d := t.TempDir()
	ctx := t.Context()
	names := []string{"č", "\xfe\xff", "\U0010fffe", "\U0010ff00", "\xef\xbf\xbd", strings.Repeat("x", 255)}
	for _, name := range names {
		p := d + "/" + name
		must(t, f.Put(ctx, Encode(p), strings.NewReader("x"), files.PutOptions{Size: 1}))
		if data, err := os.ReadFile(p); err != nil || string(data) != "x" {
			t.Fatal(name, err)
		}
	}
	must(t, f.Symlink(ctx, "č", d+"/link"))
	must(t, f.Symlink(ctx, "gone", d+"/broken"))
	entries, err := f.List(ctx, d)
	must(t, err)
	if len(entries) != 8 {
		t.Fatal(entries)
	}
	for _, e := range entries {
		stat, err := f.Stat(ctx, d+"/"+e.Name)
		must(t, err)
		if e != stat.Entry || stat.Inode == 0 {
			t.Fatal(stat, e)
		}
		if e.Name == "link" && e.TargetKind != files.File ||
			e.Name == "broken" && (e.Kind != files.Link || e.TargetKind != "") {
			t.Fatal(e)
		}
	}
	mode := uint32(0600)
	modified := int64(1000000001)
	must(t, f.SetAttributes(ctx, d+"/č", files.Attributes{Mode: &mode, Modified: &modified}))
	if info, err := f.Stat(ctx, d+"/č"); err != nil || info.Entry.Mode != mode || info.Entry.Modified != modified {
		t.Fatal(info, err)
	}
	if err := f.Rename(ctx, d+"/č", d+"/link", false); files.CodeOf(err) != files.Exists {
		t.Fatal(err)
	}
}
func TestResumeAndReplace(t *testing.T) {
	ctx, f := t.Context(), &FS{}
	p := t.TempDir() + "/" + strings.Repeat("z", 255)
	must(t, os.WriteFile(p, []byte("old"), 0600))
	opts := files.PutOptions{Part: "abc", Size: 6, Replace: true}
	err := f.Put(ctx, p, strings.NewReader("abc"), opts)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	if n, err := f.Partial(ctx, p, "abc"); err != nil || n != 3 {
		t.Fatal(n, err)
	}
	opts.Offset = 1
	if err := f.Put(ctx, p, strings.NewReader("bcdef"), opts); files.CodeOf(err) != files.Invalid {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(p); string(data) != "old" {
		t.Fatal(string(data))
	}
	opts.Offset = 3
	must(t, f.Put(ctx, p, strings.NewReader("def"), opts))
	if data, _ := os.ReadFile(p); string(data) != "abcdef" {
		t.Fatal(string(data))
	}
	if n, err := f.Partial(ctx, p, "abc"); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if err := f.Put(ctx, p, strings.NewReader("excess"), files.PutOptions{Size: 4, Replace: true}); err == nil {
		t.Fatal("oversized body")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	err = f.Put(cancelled, p, strings.NewReader(""), files.PutOptions{Replace: true})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(p); string(data) != "abcdef" {
		t.Fatal(string(data))
	}
}

func TestEveryChangeIsAnnounced(t *testing.T) {
	root, ctx := t.TempDir(), t.Context()
	var changed []string
	disk := &FS{
		Storage: func() []string { return []string{root} },
		Changed: func(name string) { changed = append(changed, strings.TrimPrefix(name, root)) },
	}
	expect := func(err error, names ...string) {
		t.Helper()
		must(t, err)
		if !slices.Equal(changed, names) {
			t.Fatal(changed, names)
		}
		changed = nil
	}
	file := root + "/č/one"
	expect(disk.Mkdir(ctx, root+"/č", 0700), "/č")
	for _, replace := range []bool{false, true} {
		options := files.PutOptions{Size: 1, Replace: replace, Part: "part"}
		expect(disk.Put(ctx, file, strings.NewReader("1"), options), "/č/one")
	}
	entry, err := disk.Stat(ctx, file)
	must(t, err)
	expect(disk.Copy(ctx, file, root+"/two", entry.Entry, files.PutOptions{Size: 1}, func(int64) error { return nil }), "/two")
	expect(disk.Rename(ctx, root+"/two", root+"/TWO", false), "/two", "/TWO")
	id, err := disk.Trash(ctx, root+"/č")
	expect(err, "/č")
	expect(disk.Restore(ctx, []string{id}), "/č")
	expect(disk.Remove(ctx, root+"/TWO"), "/TWO")
	if err := disk.Mkdir(ctx, root+"/č", 0700); err == nil || changed != nil {
		t.Fatal(err, changed)
	}
}

func TestPlacesUseOnlyMountTable(t *testing.T) {
	d := t.TempDir()
	f := &FS{Home: d, MountInfo: d + "/table"}
	must(t, os.WriteFile(f.MountInfo, []byte("1 0 0:1 / / rw - ext4 /dev/x rw\n"+
		"2 1 0:2 / /srv/nas\\040disk rw - autofs systemd rw\n"+
		"3 2 0:3 / /srv/nas\\040disk rw - nfs4 nas:/srv/data rw\n"+
		"4 1 0:4 / /media/disk rw - vfat /dev/y rw\n"), 0600))
	v, err := f.Places(t.Context())
	must(t, err)
	if len(v) != 4 || v[2].Kind != api.Network || v[2].Path != "/srv/nas disk" || v[3].Kind != api.Removable {
		t.Fatal(v)
	}
}

func TestStorageRoots(t *testing.T) {
	phone, card := t.TempDir(), t.TempDir()
	f := &FS{Storage: func() []string { return []string{phone, card} }}
	p, err := f.Places(t.Context())
	must(t, err)
	if len(p) != 2 || p[0].Path != phone || p[1].Path != card || p[0].Kind != api.Storage || p[1].Kind != api.Removable {
		t.Fatal(p)
	}
	must(t, os.Mkdir(phone+"/dir", 0700))
	must(t, os.WriteFile(phone+"/file", nil, 0600))
	entries, err := f.List(t.Context(), phone)
	must(t, err)
	for _, e := range entries {
		if want := map[string]uint32{"dir": 0755, "file": 0644}[e.Name]; e.Mode != want {
			t.Errorf("%s: %o", e.Name, e.Mode)
		}
	}
	for folder, root := range map[string]string{phone + "/dir": phone, card: card} {
		if space, err := f.Space(t.Context(), folder); err != nil || space.Mount != root {
			t.Error(folder, space, err)
		}
	}
}

func TestBrowseLinkAndAvoidAutomount(t *testing.T) {
	root := t.TempDir()
	disk := &FS{MountInfo: root + "/mounts"}
	must(t, os.Mkdir(root+"/dir", 0700))
	must(t, os.Symlink("dir", root+"/link"))
	must(t, os.WriteFile(root+"/dir/drive", nil, 0600))
	line := "9 3 1:1 / " + root + "/dir/drive rw - autofs systemd rw\n"
	must(t, os.WriteFile(disk.MountInfo, []byte(line), 0600))
	entries, err := disk.List(t.Context(), root+"/dir")
	must(t, err)
	if len(entries) != 1 || entries[0].Kind != files.Dir {
		t.Fatal(entries)
	}
	entries, err = disk.List(t.Context(), root+"/link")
	must(t, err)
	if len(entries) != 1 || entries[0].Name != "drive" {
		t.Fatal(entries)
	}
	if _, err := ListTree(t.Context(), disk, root+"/link"); err == nil {
		t.Fatal("traversed a link")
	}
}

func TestResumeEmptyPartButNeverWriteThroughAnotherName(t *testing.T) {
	disk := FS{}
	dir := t.TempDir()
	target := dir + "/new"
	part := dir + "/.new.id.part"
	must(t, os.WriteFile(part, nil, 0600))
	opts := files.PutOptions{Part: "id", Size: 2}
	must(t, disk.Put(t.Context(), target, strings.NewReader("ok"), opts))
	must(t, os.Link(target, part))
	opts.Offset = 2
	opts.Size = 4
	if err := disk.Put(t.Context(), target, strings.NewReader("no"), opts); err == nil {
		t.Fatal("appended to a hard link")
	}
	must(t, disk.DropPartial(t.Context(), target, "id"))
	data, err := os.ReadFile(target)
	must(t, err)
	if string(data) != "ok" {
		t.Fatal(data)
	}
	must(t, os.Symlink(target, part))
	if err := disk.DropPartial(t.Context(), target, "id"); err == nil {
		t.Fatal("accepted a symlink")
	}
}

type oldRename struct {
	fs.LoopbackNode
	called func()
}

func (n *oldRename) Rename(ctx context.Context, name string, parent fs.InodeEmbedder, target string, flags uint32) syscall.Errno {
	if flags != 0 {
		n.called()
		return syscall.EOPNOTSUPP
	}
	return n.LoopbackNode.Rename(ctx, name, parent, target, flags)
}

func TestCancelledRenameOnSimpleDisk(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	below, disk := fusetest.Mount(t, 0, func(root *fs.LoopbackRoot) fs.InodeEmbedder {
		return &oldRename{LoopbackNode: fs.LoopbackNode{RootData: root}, called: cancel}
	})
	must(t, os.WriteFile(below+"/file", nil, 0600))
	err := (&FS{}).Rename(ctx, disk+"/file", disk+"/other", false)
	if _, e := os.Stat(below + "/file"); e != nil || !errors.Is(err, context.Canceled) {
		t.Fatal(err, e)
	}
}

func TestFileReplacedWhileLookingForTrash(t *testing.T) {
	dir := t.TempDir()
	name := dir + "/file"
	must(t, os.WriteFile(name, nil, 0600))
	disk := &FS{}
	old, err := disk.Stat(t.Context(), name)
	must(t, err)
	disk.Storage = func() []string {
		os.WriteFile(name, []byte("other"), 0600)
		return []string{dir}
	}
	_, err = disk.Trash(files.WithReplacement(t.Context(), old.Identity()), name)
	left, _ := os.ReadDir(dir + "/.Trash-easyfile/info")
	if _, e := os.Stat(name); e != nil || files.CodeOf(err) != files.Changed || len(left) != 0 {
		t.Fatal(err, e, left)
	}
}

func TestCancelledJobLeavesTheFile(t *testing.T) {
	name := t.TempDir() + "/file"
	if err := os.WriteFile(name, nil, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	f := &FS{}
	for _, err := range []error{f.Remove(ctx, name), f.Rename(ctx, name, name+"2", false)} {
		if !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	}
	if _, err := os.Stat(name); err != nil {
		t.Error(err)
	}

	ctx, cancel = context.WithCancel(t.Context())
	free := lockName(name + "2")
	done := make(chan error)
	go func() { done <- f.Rename(ctx, name, name+"2", true) }()
	time.Sleep(25 * time.Millisecond)
	cancel()
	free()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

func TestLinkToAVanishedFolder(t *testing.T) {
	dir := t.TempDir()
	must(t, os.Mkdir(dir+"/folder", 0700))
	open, err := os.Open(dir + "/folder")
	must(t, err)
	defer open.Close()
	must(t, os.Remove(dir+"/folder"))
	// The system still opens the folder through the link, but its path leads nowhere.
	must(t, os.Symlink("/proc/self/fd/"+strconv.Itoa(int(open.Fd())), dir+"/link"))
	if d, err := new(FS).Stat(t.Context(), dir+"/link"); err != nil || d.Entry.Kind != files.Link || d.Entry.TargetKind != "" {
		t.Fatal(d, err)
	}
}

func TestOptionalMetadataDoesNotHideIOErrors(t *testing.T) {
	for _, err := range []error{syscall.EPERM, syscall.ENOTSUP, syscall.EINVAL, syscall.ENOSYS} {
		if MetadataError(&os.PathError{Err: err}) != nil {
			t.Fatal(err)
		}
	}
	if !errors.Is(MetadataError(syscall.EIO), syscall.EIO) {
		t.Fatal("lost IO error")
	}
}

func TestStatOwnerAndGroup(t *testing.T) {
	dir := t.TempDir()
	info, err := os.Stat(dir)
	must(t, err)
	stat := info.Sys().(*syscall.Stat_t)
	owner := strconv.FormatUint(uint64(stat.Uid), 10)
	if u, err := user.LookupId(owner); err == nil {
		owner = u.Username
	}
	group := strconv.FormatUint(uint64(stat.Gid), 10)
	if g, err := user.LookupGroupId(group); err == nil {
		group = g.Name
	}
	disk := &FS{}
	for range 2 {
		detail, err := disk.Stat(t.Context(), dir)
		must(t, err)
		if detail.Owner != owner || detail.Group != group {
			t.Fatal("unexpected file owner or group")
		}
	}
}

func TestOnlyOneReplacementOfApprovedTarget(t *testing.T) {
	dir := t.TempDir()
	target := dir + "/out"
	disk := &FS{}
	must(t, os.WriteFile(target, []byte("old"), 0600))
	info, err := disk.Stat(t.Context(), target)
	must(t, err)
	ctx := files.WithReplacement(t.Context(), info.ETag)
	results := make(chan error, 2)
	for _, name := range []string{"a", "b"} {
		src := dir + "/" + name
		must(t, os.WriteFile(src, []byte(name), 0600))
		go func() { results <- disk.Rename(ctx, src, target, true) }()
	}
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	if first != nil || files.CodeOf(second) != files.Exists {
		t.Fatal(first, second)
	}
	err = disk.Put(ctx, target, strings.NewReader("stale"), files.PutOptions{Size: 5, Replace: true})
	if files.CodeOf(err) != files.Exists {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, name := range []string{"a", "b", "out"} {
		data, err := os.ReadFile(dir + "/" + name)
		if !os.IsNotExist(err) {
			must(t, err)
			found[string(data)] = true
		}
	}
	if !found["a"] || !found["b"] {
		t.Fatal(found)
	}
}

func TestDropMarkedOnlyTouchesTheChosenFileAndJob(t *testing.T) {
	dir := t.TempDir()
	target := dir + "/" + strings.Repeat("x", 232)
	const mark = "a1234567deadbeef"
	part := mark + "0123456789abcdef"
	own, err := partName(target, part)
	must(t, err)
	other, err := partName(target, "b"+part[1:])
	must(t, err)
	sibling, err := partName(dir+"/sibling", part)
	must(t, err)
	for _, p := range []string{own, other, sibling} {
		must(t, os.WriteFile(p, []byte("partial"), 0600))
	}
	must(t, DropMarked(t.Context(), target, mark))
	if _, err := os.Stat(own); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, p := range []string{other, sibling} {
		data, err := os.ReadFile(p)
		if err != nil || string(data) != "partial" {
			t.Fatal(p, err)
		}
	}
}
