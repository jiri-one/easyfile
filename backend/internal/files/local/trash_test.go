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
	disk := FS{Storage: []string{root, root + "/card"}}
	must(t, os.Mkdir(root+"/card", 0700))
	for _, dir := range disk.Storage {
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
	for _, dir := range disk.Storage {
		_, err := os.Stat(dir + "/one")
		must(t, err)
	}
}

func TestSymlinkedTrashIsRefused(t *testing.T) {
	root, target := t.TempDir(), t.TempDir()
	disk := FS{Storage: []string{root}}
	must(t, os.Symlink(target, root+"/.Trash-easyfile"))
	must(t, os.WriteFile(root+"/one", nil, 0600))
	if _, err := disk.Trash(t.Context(), root+"/one"); files.CodeOf(err) != files.NoTrash {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(target); err != nil || len(entries) > 0 {
		t.Fatal(entries, err)
	}
}
