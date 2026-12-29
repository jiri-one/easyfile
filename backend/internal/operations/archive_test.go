package operations

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

func TestUnpackTarballsOfOtherPrograms(t *testing.T) {
	decode := func(text string) []byte {
		data, err := base64.StdEncoding.DecodeString(text)
		must(t, err)
		return data
	}
	bz2 := decode("QlpoOTFBWSZTWYokX10AAHH7gMkAAAFAAfeABAB2IZ5gCAggAFRCntUNGmho9QNPU2oJIpkAAAaB9KodCD2CEIvlhSUO0UCG" +
		"THEbYChFwNJiKa2iKX6IsFS6AwAKb7sKdUb1qu8avKWpmZF+LuSKcKEhFEi+ug==")
	plain, err := io.ReadAll(bzip2.NewReader(bytes.NewReader(bz2)))
	must(t, err)
	for ext, data := range map[string][]byte{
		".tar": plain, ".tar.bz2": bz2, ".TBZ2": bz2,
		".tar.xz": decode("/Td6WFoAAATm1rRGBMBzgFAhARwAAAAAAAAAAN3vzVTgJ/8Aa10AMhpKpyW/jDHQ7ZJE0Y5n/X8xKplN15m6aq0gFJiQ" +
			"U2P4ks7X69sWy6sb6YiQmPEs4wOLKSH48tfhf5NnM8y8Q0beL9/8LiJuWD3McpC6zv0Uwe1iSQ1Ke7NPqrslu2FpvvEwaEVWFVGo6gAA" +
			"AJBXS5y2A4KBAAGPAYBQAADrwzaQscRn+wIAAAAABFla"),
	} {
		dir := t.TempDir()
		must(t, os.WriteFile(dir+"/data"+ext, data, 0600))
		run := &testRun{disk: &local.FS{}}
		_, err := Run(t.Context(), run, job(api.Unpack, dir, dir+"/data"+ext), run, Options{})
		must(t, err)
		if body, err := os.ReadFile(dir + "/dir/note.txt"); err != nil || string(body) != "body" || len(run.errors) > 0 {
			t.Errorf("%s: %q, %v, %v", ext, body, err, run.errors)
		}
	}
	if Validate(job(api.Pack, "/data.tar.bz2", "/dir")) == nil {
		t.Error("nothing here writes bzip2")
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

type zipReads struct {
	files.FS
	calls int
}

func (z *zipReads) Open(ctx context.Context, p string, offset int64) (io.ReadCloser, error) {
	z.calls++
	return z.FS.Open(ctx, p, offset)
}

func TestRemoteZipSkipsUnsupportedMemberAndReusesStream(t *testing.T) {
	file, dst := t.TempDir()+"/items.zip", t.TempDir()
	out, err := os.Create(file)
	must(t, err)
	z := zip.NewWriter(out)
	_, err = z.CreateRaw(&zip.FileHeader{Name: "unknown", Method: 9})
	must(t, err)
	w, err := z.CreateHeader(&zip.FileHeader{Name: "good", Method: zip.Store})
	must(t, err)
	content := bytes.Repeat([]byte("data"), 1<<19)
	_, err = w.Write(content)
	must(t, err)
	must(t, z.Close())
	must(t, out.Close())
	d := &zipReads{FS: &local.FS{}}
	run := &testRun{disk: &local.FS{}, other: d}
	spec := job(api.Unpack, dst, file)
	spec.Sources[0].FS = "other"
	_, err = Run(t.Context(), run, spec, run, Options{})
	must(t, err)
	actual, err := os.ReadFile(dst + "/good")
	must(t, err)
	if !bytes.Equal(actual, content) || d.calls > 5 || len(run.errors) != 1 || files.CodeOf(run.errors[0]) != files.Unsupported {
		t.Fatal(d.calls, run.errors)
	}
}

func TestArchiveFolderBudgetBeforeExtraction(t *testing.T) {
	dest := t.TempDir()
	for _, name := range []string{"folder/member", strings.Repeat("x", 4097)} {
		run := &testRun{disk: &local.FS{}}
		x := extraction{plan: &plan{ctx: t.Context(), control: run, dest: run.disk, spec: job(api.Unpack, dest, "/data.zip")}, index: make(map[memberKey]*item), folderBytes: windowLimit - 1}
		if err := x.inspect(name, files.Entry{Kind: files.File}, nil); files.CodeOf(err) != files.Invalid || len(x.items) > 0 {
			t.Fatal(err)
		}
	}
}

func TestKeepBothPreservesArchiveExtension(t *testing.T) {
	for _, ext := range []string{".tar.gz", ".tar.zst", ".TAR.GZ", ".tar.bz2", ".tar.xz"} {
		name := "backup" + ext
		second := "backup (2)" + ext
		if numbered(name, 2) != second || !Numbered(name, second) || !canUnpack(second) {
			t.Fatal(second)
		}
	}
}

func TestUnpackRepairsOnlyItsOwnFiles(t *testing.T) {
	const data = "the whole letter"
	zeros := string(make([]byte, len(data)))
	date, old := time.Unix(1_700_000_001, 0), time.Unix(0, 0)
	run := &testRun{disk: &local.FS{}}
	from := t.TempDir()
	must(t, os.WriteFile(from+"/letter", []byte(data), 0600))
	for _, packed := range []time.Time{date, old} {
		must(t, os.Chtimes(from+"/letter", packed, packed))
		_, err := Run(t.Context(), run, job(api.Pack, from+"/"+packed.Format("2006")+".zip", from+"/letter"), run, Options{})
		must(t, err)
	}
	for _, c := range []struct {
		left         string
		packed, date time.Time
		own          bool
	}{
		{"", date, time.Now(), true},
		{data[:5], date, date, true},
		{zeros, date, date, true},
		{zeros, date, date.Add(-time.Second), true}, // FAT
		{zeros, date, date.Add(time.Second), false},
		{"another " + data, date, date, false},
		{data, old, time.Date(1980, 1, 1, 0, 0, 0, 0, time.FixedZone("", 7200)), true}, // FAT has no older date.
		{data, old, time.Date(1980, 1, 2, 0, 0, 0, 0, time.FixedZone("", 7200)), false},
	} {
		for _, rule := range []api.Resolution{api.Ask, api.Skip, api.Newer, api.Overwrite, api.Rename} {
			for _, disk := range []files.FS{&local.FS{}, struct{ files.FS }{&local.FS{}}} {
				_, flushes := disk.(files.Syncer)
				if c.left == zeros && c.own && !flushes {
					continue // Nothing tells what a server has saved.
				}
				to := t.TempDir()
				must(t, os.WriteFile(to+"/letter", []byte(c.left), 0600))
				must(t, os.Chtimes(to+"/letter", c.date, c.date))
				run.other, run.errors, run.answer = disk, nil, api.Answer{Conflicts: rule}
				spec := job(api.Unpack, to, from+"/"+c.packed.Format("2006")+".zip")
				spec.Dest.FS, spec.Conflicts = "other", rule
				_, err := Run(t.Context(), run, spec, run, Options{Resume: true, Answer: run.answer})
				must(t, err)
				got, err := os.ReadFile(to + "/letter")
				must(t, err)
				second, _ := os.ReadFile(to + "/letter (2)")
				want, renamed, problems := data, "", 0
				switch {
				case c.own || rule == api.Overwrite:
				case rule == api.Rename:
					want, renamed = c.left, data
				default:
					want, problems = c.left, 1
				}
				if string(got) != want || string(second) != renamed || len(run.errors) != problems || problems > 0 && files.CodeOf(run.errors[0]) != files.Exists {
					t.Errorf("%+v, %s, flushes %v: %q, %q, %v", c, rule, flushes, got, second, run.errors)
				}
			}
		}
	}
}

func TestResumePackReplacesOnlyApprovedOrOwnArchive(t *testing.T) {
	source, archive := t.TempDir()+"/input", t.TempDir()+"/out.zip"
	must(t, os.WriteFile(source, []byte("data"), 0600))
	must(t, os.WriteFile(archive, []byte("approved"), 0600))
	run := &testRun{disk: &local.FS{}, answer: api.Answer{Conflicts: api.Overwrite}}
	old, err := run.disk.Stat(t.Context(), archive)
	must(t, err)
	opts := Options{Resume: true, Answer: run.answer, Approved: map[string]Approval{"out.zip": {Identity: old.Identity()}}}
	spec := job(api.Pack, archive, source)
	for range 2 {
		_, err = Run(t.Context(), run, spec, run, opts)
		must(t, err)
		if len(run.errors) > 0 || run.archive == "" {
			t.Fatal(run.errors, run.archive)
		}
		opts.ArchiveTag = run.archive
	}
	must(t, os.WriteFile(archive, []byte("someone else's archive"), 0600))
	_, err = Run(t.Context(), run, spec, run, opts)
	must(t, err)
	body, err := os.ReadFile(archive)
	must(t, err)
	if len(run.errors) != 1 || files.CodeOf(run.errors[0]) != files.Exists || string(body) != "someone else's archive" {
		t.Fatalf("errors %v, archive %q", run.errors, body)
	}
}
