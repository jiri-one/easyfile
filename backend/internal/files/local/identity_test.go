package local

import (
	"context"
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/fusetest"
	"golang.org/x/sys/unix"
)

func TestVolatileFileNumbers(t *testing.T) {
	for _, magic := range []uint32{unix.EXFAT_SUPER_MAGIC, unix.MSDOS_SUPER_MAGIC, unix.SMB_SUPER_MAGIC, unix.SMB2_SUPER_MAGIC, unix.CIFS_SUPER_MAGIC, unix.FUSE_SUPER_MAGIC} {
		if stableInodes(magic) {
			t.Errorf("trusted inode on %x", magic)
		}
	}
	if !stableInodes(unix.EXT4_SUPER_MAGIC) {
		t.Fatal("ignored stable inode")
	}
}

func TestIdentityWithoutStableFileNumbers(t *testing.T) {
	name := t.TempDir() + "/entry"
	must(t, os.WriteFile(name, []byte("example"), 0600))
	info, err := os.Lstat(name)
	must(t, err)
	var d files.Details
	Identify(&d, info, nil, name)
	must(t, os.Remove(name))
	Identify(&d, info, nil, name)
	if d.Inode != 0 {
		t.Error("reused the previous file system for an unknown mount")
	}
	before := d.ETag
	st := info.Sys().(*syscall.Stat_t)
	st.Ctim.Sec++
	Identify(&d, info, nil, name)
	if d.ETag != before {
		t.Errorf("change time altered identity from %s to %s", before, d.ETag)
	}
	must(t, os.WriteFile(name, []byte("larger entry"), 0600))
	info, err = os.Lstat(name)
	must(t, err)
	must(t, os.Remove(name))
	Identify(&d, info, nil, name)
	if d.ETag == before {
		t.Error("missed size change")
	}
}

func TestAttributeSpaceIsOptional(t *testing.T) {
	for _, err := range []error{unix.E2BIG, unix.ENOSPC, unix.ERANGE} {
		if attributeError(err) != nil {
			t.Fatal(err)
		}
	}
	if attributeError(unix.EIO) == nil {
		t.Fatal("ignored I/O error")
	}
}

func TestRenameCasePreservesTwoNames(t *testing.T) {
	dir := t.TempDir()
	must(t, os.WriteFile(dir+"/draft", nil, 0600))
	if !singleName(dir, "draft", "Draft") {
		t.Fatal("missed original")
	}
	if _, err := os.Stat(dir + "/Draft"); err == nil {
		must(t, (&FS{}).Rename(t.Context(), dir+"/draft", dir+"/Draft", false))
		if !singleName(dir, "Draft", "draft") {
			t.Fatal("case unchanged")
		}
		return
	}
	must(t, os.Link(dir+"/draft", dir+"/Draft"))
	if singleName(dir, "draft", "Draft") {
		t.Fatal("missed second link")
	}
	if err := (&FS{}).Rename(t.Context(), dir+"/draft", dir+"/Draft", false); !errors.Is(err, unix.EEXIST) {
		t.Fatal(err)
	}
}

func TestBusyPartWaits(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "part")
	must(t, err)
	defer f.Close()
	active, err := lockPart(f)
	must(t, err)
	defer active.unlock()
	if _, err := lockPart(f); files.CodeOf(err) != files.Offline || !errors.Is(err, unix.EBUSY) {
		t.Fatal(err)
	}
}

func TestReplaceLastLink(t *testing.T) {
	disk, dir := &FS{}, t.TempDir()
	target, source := dir+"/out", dir+"/new"
	must(t, os.WriteFile(target, []byte("old"), 0600))
	must(t, os.WriteFile(source, []byte("new"), 0600))
	must(t, os.Link(target, dir+"/other"))
	approved, err := disk.Stat(t.Context(), target)
	must(t, err)
	must(t, os.Remove(dir+"/other"))
	ctx := files.WithReplacement(t.Context(), approved.ETag)
	must(t, disk.Rename(ctx, source, target, true))
	must(t, os.WriteFile(source, nil, 0600))
	if err := disk.Rename(ctx, source, target, true); files.CodeOf(err) != files.Exists {
		t.Errorf("stale approval accepted: %v", err)
	}
	must(t, os.Remove(target))
	if err := disk.Rename(ctx, source, target, true); files.CodeOf(err) != files.Exists {
		t.Errorf("approval of a file that is gone accepted: %v", err)
	}
}

func TestAnyFolderIsNoApprovedTarget(t *testing.T) {
	dir := t.TempDir()
	must(t, os.Mkdir(dir+"/new", 0700))
	must(t, os.Mkdir(dir+"/out", 0700))
	ctx := files.WithReplacement(t.Context(), files.AnyDir)
	if err := new(FS).Rename(ctx, dir+"/new", dir+"/out", true); files.CodeOf(err) != files.Exists {
		t.Fatal(err)
	}
}

func TestCaseOfAKnownFile(t *testing.T) {
	f, dir := &FS{}, t.TempDir()
	must(t, os.WriteFile(dir+"/draft", nil, 0600))
	seen, err := f.Stat(t.Context(), dir+"/draft")
	must(t, err)
	must(t, renameCase(files.WithIdentity(t.Context(), seen.Identity()), dir+"/draft", dir+"/Draft"))
	if _, err := os.Stat(dir + "/Draft"); err != nil {
		t.Fatal(err)
	}
}

// keptSpelling answers a change of spelling without making it. Somebody saves the file before its folder is read.
type keptSpelling struct {
	fs.LoopbackNode
	answer syscall.Errno
}

func (n *keptSpelling) Rename(ctx context.Context, name string, parent fs.InodeEmbedder, to string, flags uint32) syscall.Errno {
	if strings.EqualFold(name, to) {
		return n.answer
	}
	return n.LoopbackNode.Rename(ctx, name, parent, to, flags)
}

func (n *keptSpelling) OpendirHandle(ctx context.Context, flags uint32) (fs.FileHandle, uint32, syscall.Errno) {
	os.WriteFile(n.RootData.Path+"/draft", []byte("newer"), 0600)
	return n.LoopbackNode.OpendirHandle(ctx, flags)
}

func TestNewerFileDuringAChangeOfSpelling(t *testing.T) {
	for _, answer := range []syscall.Errno{0, syscall.EEXIST} {
		below, above := fusetest.Mount(t, 0, func(root *fs.LoopbackRoot) fs.InodeEmbedder {
			return &keptSpelling{fs.LoopbackNode{RootData: root}, answer}
		})
		must(t, os.WriteFile(below+"/draft", []byte("old"), 0600))
		seen, err := new(FS).Stat(t.Context(), above+"/draft")
		must(t, err)
		err = new(FS).Rename(files.WithIdentity(t.Context(), seen.Identity()), above+"/draft", above+"/Draft", false)
		if data, _ := os.ReadFile(below + "/draft"); files.CodeOf(err) != files.Changed || string(data) != "newer" {
			t.Error(answer, err, string(data))
		}
	}
}
