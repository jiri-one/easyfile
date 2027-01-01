package local

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/fusetest"
)

func TestTimesOnACard(t *testing.T) {
	for _, android := range []int{11, 12} {
		t.Run(fmt.Sprint(android), func(t *testing.T) {
			below, card := fusetest.Card(t, android)
			phone, ctx := t.TempDir(), t.Context()
			f := &FS{Storage: func() []string { return []string{phone, card} }}
			tags := map[string]string{}
			photo := time.Date(2026, 7, 1, 18, 20, 31, 123456789, time.UTC)
			dated, undated := photo.UnixNano(), int64(1_500_000_000)
			for name, modified := range map[string]*int64{"photo": &dated, "undated": &undated, "new": nil} {
				var tag string
				opts := files.PutOptions{Size: 5, Attributes: files.Attributes{Modified: modified}, StoredETag: &tag}
				must(t, f.Put(ctx, card+"/"+name, strings.NewReader("photo"), opts))
				tags[name] = tag
			}
			check := func() {
				t.Helper()
				for name, tag := range tags {
					d, err := f.Stat(ctx, card+"/"+name)
					must(t, err)
					kept, err := os.Stat(below + "/" + name)
					must(t, err)
					if d.ETag != tag || d.Entry.Modified != kept.ModTime().UnixNano() {
						t.Errorf("%s: %s became %s, the card has %s", name, tag, d.ETag, kept.ModTime())
					}
				}
			}
			check()

			for _, name := range []string{"/from another program", "/opened at once"} {
				must(t, os.WriteFile(card+name, []byte("photo"), 0600))
				must(t, os.Chtimes(card+name, time.Time{}, photo))
			}
			opened, err := f.Stat(ctx, card+"/opened at once")
			must(t, err)
			copyAll := func(from, to string) {
				t.Helper()
				entries, err := f.List(ctx, from)
				must(t, err)
				if len(entries) != 5 {
					t.Fatal(entries)
				}
				for _, e := range entries {
					var tag string
					opts := files.PutOptions{Size: e.Size, Replace: true, StoredETag: &tag}
					must(t, f.Copy(ctx, from+"/"+e.Name, to+"/"+e.Name, e, opts, func(int64) error { return nil }))
					if to == card {
						tags[e.Name] = tag
					}
				}
			}
			copyAll(card, phone)
			check()
			if now, err := f.Stat(ctx, card+"/opened at once"); err != nil || now != opened {
				t.Error(opened, "became", now, err)
			}
			copyAll(phone, card)
			copyAll(card, phone)
			check()
			must(t, os.Chtimes(card+"/photo", time.Time{}, photo))
			seen, err := f.Stat(ctx, card+"/photo")
			must(t, err)
			must(t, f.Remove(files.WithIdentity(ctx, seen.ETag), card+"/photo"))
		})
	}
}
