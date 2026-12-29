package local

import (
	"os"
	"strings"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/files"
)

func TestHomeTrashAndMissingParent(t *testing.T) {
	dir := t.TempDir()
	disk := FS{Home: dir, DataDir: dir + "/data"}
	name := dir + "/parent/" + strings.Repeat("x", 247) + "% \n\xff"
	must(t, os.Mkdir(dir+"/parent", 0700))
	ids := []string{}
	for _, body := range []string{"first", "second"} {
		must(t, os.WriteFile(name, []byte(body), 0600))
		id, err := disk.Trash(t.Context(), Encode(name))
		must(t, err)
		ids = append(ids, id)
	}
	must(t, os.Remove(dir+"/parent"))
	items, err := disk.ListTrash(t.Context())
	must(t, err)
	if len(items) != 2 || items[0].Path != Encode(name) {
		t.Fatal(items)
	}
	must(t, disk.Restore(t.Context(), ids[:1]))
	if err := disk.Restore(t.Context(), ids[1:]); files.CodeOf(err) != files.Exists {
		t.Fatal(err)
	}
	data, err := os.ReadFile(name)
	must(t, err)
	if string(data) != "first" {
		t.Fatal(data)
	}
	must(t, disk.DeleteTrash(t.Context(), nil))
	if items, err := disk.ListTrash(t.Context()); err != nil || len(items) != 0 {
		t.Fatal(items, err)
	}
}

func TestTrashOnEachStorageRoot(t *testing.T) {
	root := t.TempDir()
	roots := []string{root, root + "/card"}
	disk := FS{Storage: func() []string { return roots }}
	must(t, os.Mkdir(root+"/card", 0700))
	for _, dir := range roots {
		must(t, os.WriteFile(dir+"/one", nil, 0600))
		_, err := disk.Trash(t.Context(), dir+"/one")
		must(t, err)
		_, err = os.Stat(dir + "/.Trash-easyfile/files/one")
		must(t, err)
	}
	items, err := disk.ListTrash(t.Context())
	must(t, err)
	if len(items) != 2 {
		t.Fatal(items)
	}
	must(t, disk.Restore(t.Context(), []string{items[0].ID, items[1].ID}))
	for _, dir := range roots {
		_, err := os.Stat(dir + "/one")
		must(t, err)
	}
}

func TestSymlinkedTrashIsRefused(t *testing.T) {
	root, target := t.TempDir(), t.TempDir()
	disk := FS{Storage: func() []string { return []string{root} }}
	must(t, os.Symlink(target, root+"/.Trash-easyfile"))
	must(t, os.WriteFile(root+"/one", nil, 0600))
	if _, err := disk.Trash(t.Context(), root+"/one"); files.CodeOf(err) != files.NoTrash {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(target); err != nil || len(entries) > 0 {
		t.Fatal(entries, err)
	}
}

func TestTrashOnMountedFilesystems(t *testing.T) {
	for _, typ := range []string{"nfs4", "cifs", "fuse.sshfs", "fuse.foreign", "tmpfs", "zfs"} {
		t.Run(typ, func(t *testing.T) {
			dir, mount := t.TempDir(), t.TempDir()
			disk := FS{Home: dir + "/absent", MountInfo: dir + "/mounts"}
			table := "3 2 1:1 / " + mount + " rw - autofs systemd rw\n" +
				"4 3 1:1 / " + mount + " rw - " + typ + " volume rw\n"
			must(t, os.WriteFile(disk.MountInfo, []byte(table), 0600))
			must(t, os.WriteFile(mount+"/file", []byte("hello"), 0600))
			id, err := disk.Trash(t.Context(), mount+"/file")
			must(t, err)
			items, err := disk.ListTrash(t.Context())
			must(t, err)
			if len(items) != 1 || items[0].ID != id || items[0].Path != mount+"/file" {
				t.Fatal(items)
			}
			for _, hidden := range []string{"autofs", "proc", "fuse.easyfile"} {
				line := "3 2 1:1 / " + mount + " rw - " + hidden + " volume rw\n"
				must(t, os.WriteFile(disk.MountInfo, []byte(line), 0600))
				items, err = disk.ListTrash(t.Context())
				must(t, err)
				if len(items) != 0 {
					t.Fatal(hidden, items)
				}
				if err := disk.DeleteTrash(t.Context(), []string{id}); files.CodeOf(err) != files.NotFound {
					t.Fatal(hidden, err)
				}
			}
			must(t, os.WriteFile(disk.MountInfo, []byte(table), 0600))
			must(t, disk.Restore(t.Context(), []string{id}))
			data, err := os.ReadFile(mount + "/file")
			must(t, err)
			if string(data) != "hello" {
				t.Fatal(string(data))
			}
			id, err = disk.Trash(t.Context(), mount+"/file")
			must(t, err)
			must(t, disk.DeleteTrash(t.Context(), []string{id}))
			items, err = disk.ListTrash(t.Context())
			must(t, err)
			if len(items) != 0 {
				t.Fatal(items)
			}
		})
	}
}

func TestTrashDeleteRefusesMount(t *testing.T) {
	dir := t.TempDir()
	disk := &FS{Home: dir, DataDir: dir + "/data", MountInfo: dir + "/mounts"}
	must(t, os.WriteFile(disk.MountInfo, nil, 0600))
	must(t, os.MkdirAll(dir+"/tree/drive", 0700))
	must(t, os.WriteFile(dir+"/tree/file", nil, 0600))
	id, err := disk.Trash(t.Context(), dir+"/tree")
	must(t, err)
	tree := dir + "/data/Trash/files/tree"
	for _, mounted := range []string{tree + "/drive", tree} {
		line := "4 3 1:1 / " + mounted + " rw - tmpfs tmpfs rw\n"
		must(t, os.WriteFile(disk.MountInfo, []byte(line), 0600))
		if err := disk.DeleteTrash(t.Context(), []string{id}); files.CodeOf(err) != "mounted" {
			t.Fatal(err)
		}
		_, err = os.Stat(tree + "/file")
		must(t, err)
	}
}

func TestReusedTrashName(t *testing.T) {
	dir := t.TempDir()
	disk := FS{Storage: func() []string { return []string{dir} }}
	name := dir + "/draft"
	must(t, os.WriteFile(name, nil, 0600))
	old, err := disk.Trash(t.Context(), name)
	must(t, err)
	must(t, disk.Restore(t.Context(), []string{old}))
	current, err := disk.Trash(t.Context(), name)
	must(t, err)
	if disk.DeleteTrash(t.Context(), []string{old}) == nil {
		t.Fatal("old ID deleted newer item")
	}
	must(t, disk.Restore(t.Context(), []string{current}))
}

func TestTrashFollowsMountOfDataDirectory(t *testing.T) {
	home, store, bind := t.TempDir(), t.TempDir(), t.TempDir()
	d := FS{Home: home, DataDir: store, MountInfo: home + "/mounts"}
	table := "1 0 1:1 / " + home + " rw - ext4 /dev/a rw\n" +
		"2 1 1:1 /sub " + bind + " rw - ext4 /dev/a rw\n" +
		"3 0 1:2 / " + store + " rw - ext4 /dev/b rw\n"
	must(t, os.WriteFile(d.MountInfo, []byte(table), 0600))
	for _, dir := range []string{home, bind, store} {
		must(t, os.WriteFile(dir+"/draft", nil, 0600))
		id, err := d.Trash(t.Context(), dir+"/draft")
		must(t, err)
		want := d.homeBin()
		if dir != store {
			want = diskBins(dir)[1]
		}
		_, err = os.Stat(want.dir + "/files/draft")
		must(t, err)
		must(t, d.Restore(t.Context(), []string{id}))
	}
}
