package compare

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"golang.org/x/sys/unix"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func write(t *testing.T, p, body string, stamp int64) {
	t.Helper()
	check(t, os.MkdirAll(path.Dir(p), 0700))
	check(t, os.WriteFile(p, []byte(body), 0600))
	when := time.Unix(0, stamp)
	check(t, os.Chtimes(p, when, when))
}

func collect(t *testing.T, left, right files.FS, q api.Compare) (map[string]api.Difference, *api.CompareDone) {
	t.Helper()
	ch, err := Start(t.Context(), left, right, q)
	check(t, err)
	rows := map[string]api.Difference{}
	var done *api.CompareDone
	for d := range ch {
		if done != nil {
			t.Fatal("data after done")
		}
		switch {
		case d.Done != nil:
			done = d.Done
		case d.Progress == nil:
			if _, ok := rows[d.Path]; ok || d.Path == "" {
				t.Fatal(d)
			}
			rows[d.Path] = d
		}
	}
	return rows, done
}

func TestComparison(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	const now = 1735459200123456789
	for _, p := range []string{a, b} {
		write(t, p+"/same", "a", now)
		write(t, p+"/different", "x", now)
		write(t, p+"/time", "b", now)
		write(t, p+"/size", "a", now)
		check(t, os.Symlink("../never-follow", p+"/same-link"))
	}
	write(t, b+"/different", "y", now)
	write(t, b+"/time", "b", now+1)
	write(t, b+"/size", "longer", now)
	check(t, os.Symlink("one", a+"/link"))
	check(t, os.Symlink("two", b+"/link"))
	write(t, a+"/kind/nested", "a", now)
	write(t, b+"/kind", "b", now)
	write(t, b+"/only", "b", now)
	write(t, a+"/extra/sub/ok", "1234", now+1)
	for _, p := range []string{".git/a", "lost+found/a", ".Trash-1000/file", ".Trash-easyfile/file", ".Trash/a", ".x.123.part", "DRAFT FILE", "file.Tmp", "á1"} {
		write(t, a+"/extra/sub/"+p, "ignored", now)
	}
	check(t, unix.Mkfifo(a+"/pipe", 0600))
	for _, p := range []string{"/extra/sub", "/extra"} {
		check(t, os.Chtimes(a+p, time.Unix(1, 0), time.Unix(1, 0)))
	}
	q := api.Compare{Left: api.Location{Path: a}, Right: api.Location{Path: b}, LeaveOut: `.GIT "*.tmp" "draft file" Á?`}
	disk := &local.FS{}
	rows, done := collect(t, disk, disk, q)
	if done == nil || *done != (api.CompareDone{Same: 3, Left: 7, Right: 8}) || len(rows) != 6 ||
		rows["time"].Newer != "right" || rows["size"].Newer != "" || rows["size"].Right.Size != 6 ||
		rows["kind"].Newer != "" || rows["kind"].Left.Kind != files.Dir || rows["link"].Left.Target != "one" ||
		rows["only"].Left != nil || rows["only"].Right == nil {
		t.Fatal(done, rows)
	}
	tree := rows["extra"]
	if !tree.LeftOut || tree.Tree == nil || *tree.Tree != (api.TreeSize{Dirs: 1, Files: 1, Bytes: 4, Modified: now + 1}) {
		t.Fatal(tree)
	}
	q.Content = true
	rows, done = collect(t, disk, disk, q)
	if done == nil || done.Same != 3 || len(rows) != 6 || rows["time"].Path != "" || rows["different"].Path == "" || rows["different"].Newer != "" {
		t.Fatal(done, rows)
	}
}

func TestRoundedOnEitherDisk(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	stamp := time.Unix(1735459201, 123456789)
	for i, unit := range []time.Duration{100, time.Microsecond, time.Millisecond * 10, time.Second, time.Second * 2} {
		name := fmt.Sprintf("/%d", i)
		write(t, a+name, "a", stamp.UnixNano())
		write(t, b+name, "a", stamp.Truncate(unit).UnixNano())
	}
	for range 2 {
		disk := &local.FS{}
		rows, done := collect(t, disk, disk, api.Compare{Left: api.Location{Path: a}, Right: api.Location{Path: b}})
		if len(rows) != 0 || done == nil || done.Same != 5 {
			t.Fatal(done, rows)
		}
		a, b = b, a
	}
}

type failing struct {
	files.FS
	dir  string
	code files.Code
}

func (f failing) List(ctx context.Context, p string) ([]files.Entry, error) {
	if p == f.dir {
		return nil, &files.Error{Code: f.code, Path: p}
	}
	return f.FS.List(ctx, p)
}

func TestFailureIsNotAbsence(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	write(t, a+"/private/x", "a", 1)
	write(t, b+"/private/y", "b", 1)
	for _, side := range []string{"left", "right"} {
		q := api.Compare{Left: api.Location{Path: a}, Right: api.Location{Path: b}}
		disk := &local.FS{}
		var left, right files.FS = disk, disk
		if side == "left" {
			left = failing{disk, a + "/private", files.Denied}
		} else {
			right = failing{disk, b + "/private", files.Denied}
		}
		rows, done := collect(t, left, right, q)
		if len(rows) != 1 || rows["private"].Side != side || rows["private"].Error.Code != files.Denied || done == nil || *done != (api.CompareDone{}) {
			t.Fatal(done, rows)
		}
		_, done = collect(t, left, failing{disk, b + "/private", files.Offline}, q)
		if done != nil {
			t.Fatal(done)
		}
	}
}

type blockedFiles struct {
	files.FS
	opened chan struct{}
}

func (d blockedFiles) Open(ctx context.Context, _ string, _ int64) (io.ReadCloser, error) {
	select {
	case d.opened <- struct{}{}:
	case <-ctx.Done():
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestBoundedReadersStopOnCancel(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	for _, root := range []string{a, b} {
		for i := range 33 {
			write(t, fmt.Sprintf("%s/%d/data", root, i), "a", 1)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	disk := blockedFiles{&local.FS{}, make(chan struct{}, 3)}
	ch, err := Start(ctx, disk, disk, api.Compare{Left: api.Location{Path: a}, Right: api.Location{Path: b}, Content: true})
	check(t, err)
	for range 2 {
		select {
		case <-disk.opened:
		case <-time.After(2 * time.Second):
			t.Fatal("two readers did not start")
		}
	}
	select {
	case <-disk.opened:
		t.Fatal("more than two files open")
	case <-time.After(20 * time.Millisecond):
	}
	healthy, stop := context.WithTimeout(t.Context(), 2*time.Second)
	defer stop()
	right := &local.FS{}
	other, err := Start(healthy, right, right, api.Compare{Left: api.Location{Path: a}, Right: api.Location{Path: b}, Content: true})
	check(t, err)
	var done *api.CompareDone
	for row := range other {
		if row.Done != nil {
			done = row.Done
		}
	}
	if done == nil || done.Same != 33 {
		t.Fatal("blocked by another comparison", done)
	}
	cancel()
	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("result after cancellation")
		}
	case <-time.After(100 * time.Millisecond):
		t.Fatal("readers did not stop")
	}
}

type truncated struct{ files.FS }

func (truncated) Open(context.Context, string, int64) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("a")), nil
}

func TestIncompleteContents(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	for _, root := range []string{a, b} {
		write(t, root+"/short", "abc", 1)
	}
	write(t, a+"/different", "abcd", 1)
	write(t, b+"/different", "ab", 1)
	disk := truncated{&local.FS{}}
	query := api.Compare{Left: api.Location{Path: a}, Right: api.Location{Path: b}, Content: true}
	rows, done := collect(t, disk, disk, query)
	if done == nil || done.Same != 0 || len(rows) != 2 || rows["short"].Error == nil || rows["different"].Error != nil {
		t.Fatal(rows, done)
	}
}

func TestSkipMounts(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	for _, p := range []string{"kernel", "net"} {
		write(t, a+"/"+p+"/x", "a", 1)
		write(t, b+"/"+p+"/y", "b", 2)
	}
	table := t.TempDir() + "/mounts"
	check(t, os.WriteFile(table, []byte("1 0 0:1 / "+a+"/kernel rw - proc proc rw\n2 0 0:2 / "+b+"/net rw - autofs auto rw\n"), 0600))
	disk := &local.FS{MountInfo: table}
	rows, done := collect(t, disk, disk, api.Compare{Left: api.Location{Path: a}, Right: api.Location{Path: b}})
	if len(rows) != 1 || rows["net"].Side != "right" || rows["net"].Error == nil || done == nil || done.Left != 0 {
		t.Fatal(rows, done)
	}
}

func TestUnreadableChildInMissingFolder(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	write(t, a+"/extra/private/inside", "x", 1)
	write(t, a+"/extra/public/note", "abc", 1)
	write(t, a+"/closed/inside", "y", 1)
	disk := &local.FS{}
	left := failing{failing{disk, a + "/closed", files.Denied}, a + "/extra/private", files.Denied}
	rows, done := collect(t, left, disk, api.Compare{Left: api.Location{Path: a}, Right: api.Location{Path: b}})
	d := rows["extra"]
	if done == nil || done.Left != 1 || len(rows) != 3 || !d.LeftOut || d.Tree == nil || *d.Tree != (api.TreeSize{Files: 1, Bytes: 3, Dirs: 2, Modified: d.Tree.Modified}) ||
		rows["extra/private"].Error == nil || rows["closed"].Error == nil || rows["closed"].Tree != nil {
		t.Fatal(rows, done)
	}
	if _, err := CheckTree(t.Context(), left, a+"/extra", *d.Left, *d.Tree, false); files.CodeOf(err) != files.Changed {
		t.Fatal(err)
	}
}
