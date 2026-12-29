package search

import (
	"context"
	"fmt"
	"os"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

func write(t *testing.T, name, text string) {
	t.Helper()
	if err := os.MkdirAll(path.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func collect(t *testing.T, disk files.FS, q api.Search) ([]api.Found, api.SearchDone) {
	t.Helper()
	results, err := Start(t.Context(), disk, q)
	if err != nil {
		t.Fatal(err)
	}
	var found []api.Found
	for r := range results {
		if r.Done != nil {
			if _, more := <-results; more {
				t.Fatal("result after summary")
			}
			return found, *r.Done
		}
		found = append(found, *r.Found)
	}
	t.Fatal("missing summary")
	return nil, api.SearchDone{}
}

func TestNames(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{
		"old/a.txt", "a.txt", "new/a b.txt", "new/.hidden", ".private/a.txt", "Přehled.pdf",
		"Pr\u030cehled.PDF", "x[1]ž.txt", "broken-\xff-a.md", "odd|name",
	} {
		write(t, path.Join(root, name), "hello")
	}
	if err := os.Symlink(root, root+"/loop"); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		pattern string
		want    string
	}{
		{"*.txt *.md | old x[1]", "a.txt,broken-\xff-a.md,new/a b.txt"},
		{"\"a b\" | *.md", "new/a b.txt"},
		{"\"odd|n*\"", "odd|name"},
		{"x[1]?.txt", "x[1]ž.txt"},
		{"PReHlEd", "Pr\u030cehled.PDF,Přehled.pdf"},
		{"| *.* new old", "loop,odd|name"},
	} {
		t.Run(test.pattern, func(t *testing.T) {
			q := api.Search{Location: api.Location{Path: root}, Subfolders: true}
			q.Name.Pattern = test.pattern
			hits, _ := collect(t, &local.FS{}, q)
			var got []string
			for _, hit := range hits {
				name := local.Decode(hit.Path)
				if hit.Match != nil || hit.Entry.Name != path.Base(hit.Path) {
					t.Fatalf("bad entry: %+v", hit)
				}
				got = append(got, strings.TrimPrefix(name, root+"/"))
			}
			slices.Sort(got)
			if strings.Join(got, ",") != test.want {
				t.Fatalf("got %q, want %q", got, test.want)
			}
		})
	}
}

func TestFilters(t *testing.T) {
	root := t.TempDir()
	write(t, root+"/.file.MD", "ab")
	write(t, root+"/inside/file.md", "abc")
	write(t, root+"/file.pdf", "ab")
	when := time.Unix(12345, 0)
	if err := os.Chtimes(root+"/.file.MD", when, when); err != nil {
		t.Fatal(err)
	}
	q := api.Search{
		Location: api.Location{Path: root}, Hidden: true,
		Name: api.TextMatch{Pattern: "FILE\\.m[Dd]$", Regexp: true},
		Kind: files.File, Extensions: []string{"md"}, Size: api.Limits{Min: 2, Max: 2},
		Modified: api.Limits{Min: when.UnixNano(), Max: when.UnixNano()},
	}
	hits, _ := collect(t, &local.FS{}, q)
	if len(hits) != 1 || hits[0].Entry.Name != ".file.MD" {
		t.Fatal(hits)
	}
	q.Name.MatchCase = true
	if hits, _ := collect(t, &local.FS{}, q); len(hits) != 0 {
		t.Fatal(hits)
	}
	q.Name.Pattern = "["
	if _, err := Start(t.Context(), &local.FS{}, q); files.CodeOf(err) != files.Invalid ||
		!strings.Contains(err.Error(), "name:") {
		t.Fatalf("invalid expression: %v", err)
	}
}

func TestSkipMountsAndUnreadableFolders(t *testing.T) {
	root := t.TempDir()
	for _, folder := range []string{"kernel", "idle", "ok"} {
		write(t, root+"/"+folder+"/hit", "")
	}
	unreadable := int64(1)
	if os.Geteuid() != 0 {
		write(t, root+"/closed/hit", "")
		if err := os.Chmod(root+"/closed", 0); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(root+"/closed", 0700)
		unreadable++
	}
	info := t.TempDir() + "/mounts"
	write(t, info, "1 0 0:1 / "+root+"/kernel rw - proc proc rw\n2 0 0:2 / "+root+"/idle rw - autofs auto rw\n")
	q := api.Search{Location: api.Location{Path: root}, Subfolders: true, Kind: files.File}
	hits, done := collect(t, &local.FS{MountInfo: info}, q)
	if len(hits) != 1 || hits[0].Path != root+"/ok/hit" || done.Unreadable != unreadable {
		t.Fatalf("%+v %+v", hits, done)
	}
}

func TestCancelWhenNobodyReadsResults(t *testing.T) {
	root := t.TempDir()
	for i := range 256 {
		write(t, fmt.Sprintf("%s/%d/x", root, i), "")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	results, err := Start(ctx, &local.FS{}, api.Search{Location: api.Location{Path: root}, Subfolders: true})
	if err != nil {
		t.Fatal(err)
	}
	<-results
	cancel()
	timeout := time.After(100 * time.Millisecond)
	for {
		select {
		case _, ok := <-results:
			if !ok {
				return
			}
		case <-timeout:
			t.Fatal("workers did not stop")
		}
	}
}

func TestSlowNetworkMount(t *testing.T) {
	root := t.TempDir()
	write(t, root+"/network/hidden", "")
	write(t, root+"/file", "")
	dir := t.TempDir()
	write(t, dir+"/mounts", "1 0 0:1 / "+root+"/network rw - nfs4 nas:/share rw\n")
	write(t, dir+"/stat", "#!/bin/sh\nexec /bin/sleep 20\n")
	if err := os.Chmod(dir+"/stat", 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	q := api.Search{Location: api.Location{Path: root}, Subfolders: true, Kind: files.File}
	start := time.Now()
	hits, done := collect(t, &local.FS{MountInfo: dir + "/mounts"}, q)
	elapsed := time.Since(start)
	if len(hits) != 1 || hits[0].Entry.Name != "file" || done.Unreadable != 1 || elapsed > 3*time.Second {
		t.Fatalf("%+v %+v in %s", hits, done, elapsed)
	}
}

func TestAsterisksMatchInOrderWithoutOverlap(t *testing.T) {
	for _, test := range []struct {
		pattern, name string
		want          bool
	}{
		{"*99*.dat", "file number 991.dat", true},
		{"a*bc*d*e", "abccdde", true},
		{"a*d*bc*e", "abccdde", false},
		{"a*ab", "ab", false},
		{"*cd*de", "abcde", false},
		{"**", "abc", true},
		{"a?*", "ař", true},
		{"*.txt", "x.txt.bak", false},
	} {
		if namePattern(test.pattern)(test.name) != test.want {
			t.Errorf("%q on %q, want %t", test.pattern, test.name, test.want)
		}
	}
}
