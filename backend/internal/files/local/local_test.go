package local

import (
	"context"
	"errors"
	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"io"
	"os"
	"strings"
	"testing"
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
	for _, name := range []string{"č", "\xfe\xff", "\U0010fffe", "\U0010ff00", "\xef\xbf\xbd", strings.Repeat("x", 255)} {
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
		if e.Name == "link" && e.TargetKind != files.File || e.Name == "broken" && (e.Kind != files.Link || e.TargetKind != "") {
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
	if err := f.Put(cancelled, p, strings.NewReader(""), files.PutOptions{Replace: true}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(p); string(data) != "abcdef" {
		t.Fatal(string(data))
	}
}
func TestPlacesUseOnlyMountTable(t *testing.T) {
	d := t.TempDir()
	f := &FS{Home: d, MountInfo: d + "/table"}
	must(t, os.WriteFile(f.MountInfo, []byte("1 0 0:1 / / rw - ext4 /dev/x rw\n2 1 0:2 / /srv/nas\\040disk rw - autofs systemd rw\n3 2 0:3 / /srv/nas\\040disk rw - nfs4 nas:/srv/data rw\n4 1 0:4 / /media/disk rw - vfat /dev/y rw\n"), 0600))
	v, err := f.Places(t.Context())
	must(t, err)
	if len(v) != 4 || v[2].Kind != api.Network || v[2].Path != "/srv/nas disk" || v[3].Kind != api.Removable {
		t.Fatal(v)
	}
}

func TestStorageRoots(t *testing.T) {
	f := &FS{Storage: []string{t.TempDir(), t.TempDir()}}
	p, err := f.Places(t.Context())
	must(t, err)
	if len(p) != 2 || p[0].Path != f.Storage[0] || p[1].Path != f.Storage[1] || p[1].Kind != api.Storage {
		t.Fatal(p)
	}
}
