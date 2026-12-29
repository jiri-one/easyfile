package search

import (
	"context"
	"io"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type testFS struct {
	files.FS
	blocked string
}

func (f testFS) List(ctx context.Context, p string) ([]files.Entry, error) {
	if p == f.blocked {
		return nil, &files.Error{Code: files.Denied}
	}
	return f.FS.List(ctx, p)
}

func (f testFS) Open(ctx context.Context, p string, offset int64) (io.ReadCloser, error) {
	if p == f.blocked || offset != 0 {
		return nil, &files.Error{Code: files.Denied}
	}
	return f.FS.Open(ctx, p, offset)
}

func TestSearchThroughFS(t *testing.T) {
	root := t.TempDir()
	write(t, root+"/closed/hit", "wrong")
	write(t, root+"/excluded/hit", "excluded")
	write(t, root+"/folder/report.txt", "first\nnew report")
	write(t, root+"/folder/report.pdf", "old report")
	q := api.Search{
		Location: api.Location{Path: root}, Name: api.TextMatch{Pattern: "| excluded"},
		Extensions: []string{"txt"}, Text: api.TextMatch{Pattern: "report"}, Subfolders: true,
	}
	disk := testFS{&local.FS{}, root + "/closed"}
	hits, done := collect(t, disk, q)
	if len(hits) != 1 || hits[0].Path != root+"/folder/report.txt" || hits[0].Offset != 10 ||
		done.Files != 2 || done.Unreadable != 1 {
		t.Fatal(hits, done)
	}
	disk.blocked = root + "/folder/report.txt"
	if hits, done := collect(t, disk, q); len(hits) != 0 || done.Unreadable != 1 {
		t.Fatal(hits, done)
	}
}

func TestUnreadableStartingFolder(t *testing.T) {
	root := t.TempDir()
	disk := testFS{&local.FS{}, root}
	q := api.Search{Location: api.Location{Path: root}}
	if _, err := Start(t.Context(), disk, q); files.CodeOf(err) != files.Denied {
		t.Fatalf("expected a permission error before streaming, got %v", err)
	}
}
