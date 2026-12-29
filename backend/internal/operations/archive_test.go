package operations

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

func TestArchiveRoundTrip(t *testing.T) {
	for _, ext := range []string{".zip", ".tar.gz", ".tar.zst"} {
		t.Run(ext, func(t *testing.T) {
			dir := t.TempDir()
			must(t, os.MkdirAll(dir+"/folder/nested", 0755))
			must(t, os.Mkdir(dir+"/out", 0700))
			name := "/folder/nested/\xff"
			must(t, os.WriteFile(dir+name, []byte("body"), 0640))
			must(t, os.Symlink("../broken", dir+"/folder/link"))
			archive := dir + "/data" + ext
			run := &testRun{disk: &local.FS{}}
			_, err := Run(t.Context(), run, job(api.Pack, archive, dir+"/folder"), run, Options{})
			must(t, err)
			_, err = Run(t.Context(), run, job(api.Unpack, dir+"/out", archive), run, Options{})
			must(t, err)
			if len(run.errors) > 0 {
				t.Fatal(run.errors)
			}
			body, err := os.ReadFile(dir + "/out" + name)
			must(t, err)
			if string(body) != "body" {
				t.Fatal(string(body))
			}
			target, err := os.Readlink(dir + "/out/folder/link")
			must(t, err)
			if target != "../broken" {
				t.Fatal(target)
			}
		})
	}
}

func TestArchiveSkipsEscapingAndCollidingPaths(t *testing.T) {
	dir := t.TempDir()
	dest := dir + "/out"
	must(t, os.Mkdir(dest, 0700))
	must(t, os.Symlink("..", dest+"/door"))
	archive := dir + "/archive.zip"
	out, err := os.Create(archive)
	must(t, err)
	writer := zip.NewWriter(out)
	for _, name := range []string{"../bad", filepath.Join(dir, "bad"), "door/bad", "nested/good"} {
		member, err := writer.Create(name)
		must(t, err)
		_, err = member.Write([]byte("abc"))
		must(t, err)
	}
	must(t, writer.Close())
	must(t, out.Close())
	run := &testRun{disk: &local.FS{}, answer: api.Answer{Conflicts: api.Overwrite}}
	_, err = Run(t.Context(), run, job(api.Unpack, dest, archive), run, Options{})
	must(t, err)
	if _, err := os.Lstat(dir + "/bad"); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dest + "/nested/good"); err != nil {
		t.Fatal(err)
	}
	if len(run.errors) < 3 {
		t.Fatal(run.errors)
	}
}

func writeTar(t *testing.T, headers ...tar.Header) string {
	t.Helper()
	name := t.TempDir() + "/test.tar.gz"
	out, err := os.Create(name)
	must(t, err)
	compressed := gzip.NewWriter(out)
	writer := tar.NewWriter(compressed)
	for _, h := range headers {
		must(t, writer.WriteHeader(&h))
	}
	must(t, writer.Close())
	must(t, compressed.Close())
	must(t, out.Close())
	return name
}

func TestTarLinkLimitBeforeExtraction(t *testing.T) {
	archive := writeTar(t, tar.Header{Name: "first", Typeflag: tar.TypeReg},
		tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: strings.Repeat("x", 4097)})
	run := &testRun{disk: &local.FS{}}
	out := t.TempDir()
	_, err := Run(t.Context(), run, job(api.Unpack, out, archive), run, Options{})
	if files.CodeOf(err) != files.Invalid {
		t.Fatal(err)
	}
	if _, err := os.Lstat(out + "/first"); !os.IsNotExist(err) {
		t.Fatal("started extracting an invalid archive")
	}
}

func TestUnpackOnlyRestoresPermissions(t *testing.T) {
	archive := writeTar(t, tar.Header{Name: "sub/", Typeflag: tar.TypeDir, Mode: 07750},
		tar.Header{Name: "sub/item", Typeflag: tar.TypeReg, Mode: 06750})
	out := t.TempDir()
	run := &testRun{disk: &local.FS{}}
	_, err := Run(t.Context(), run, job(api.Unpack, out, archive), run, Options{})
	must(t, err)
	for _, name := range []string{"/sub", "/sub/item"} {
		info, err := os.Stat(out + name)
		must(t, err)
		if info.Mode()&^os.ModeDir != 0750 {
			t.Fatalf("%s has mode %v", name, info.Mode())
		}
	}
}

func TestUnpackReportsDestination(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	must(t, err)
	defer root.Close()
	x := extraction{plan: &plan{spec: job(api.Unpack, dir, "/test.tar.gz")}, root: root}
	task := item{paths: &paths{target: dir + "/item"}}
	err = x.atParent(&task, func(file *item) error {
		return files.Wrap(file.target(), os.ErrPermission)
	})
	e, ok := errors.AsType[*files.Error](err)
	if !ok || e.Code != files.Denied || e.Path != dir+"/item" || strings.Contains(err.Error(), "/proc/self") {
		t.Fatal(err)
	}
}
