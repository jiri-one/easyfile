package mount

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type folders struct {
	files.FS
	remote files.FS
}

func (f folders) Resolve(ctx context.Context, l api.Location) (files.FS, error) {
	if l.FS == api.Local {
		return f.FS, nil
	}
	return f.remote, nil
}

type folderFunc func(context.Context, string) (files.Details, error)
type remoteFolder struct {
	files.FS
	stat folderFunc
}

func (r remoteFolder) Stat(ctx context.Context, p string) (files.Details, error) {
	return r.stat(ctx, p)
}

func TestMapMountedNFS(t *testing.T) {
	dir := t.TempDir()
	here := dir + "/network disk"
	if err := os.Mkdir(here, 0700); err != nil {
		t.Fatal(err)
	}
	escaped := strings.ReplaceAll(here, " ", "\\040")
	info := fmt.Sprintf("1 0 0:1 / %s rw - autofs systemd rw\n"+
		"2 1 0:2 / %s rw - nfs4 nas:/srv/data rw,addr=127.0.0.1\n"+
		"3 2 0:3 / %s/sleeping rw - autofs systemd rw\n", escaped, escaped, escaped)
	file := dir + "/mountinfo"
	if err := os.WriteFile(file, []byte(info), 0600); err != nil {
		t.Fatal(err)
	}
	disk := &local.FS{}
	conns := []api.Connection{{ID: "nas", Kind: api.EasyFile, Address: "127.0.0.1:13279"}}
	for _, c := range []struct {
		before, after int64
		same          bool
	}{{0, 0, true}, {1, 1, false}, {-1, -1, false}, {-1, 0, true}, {-1, 1, true}} {
		shift := c.before
		r := folders{FS: disk, remote: remoteFolder{
			stat: func(ctx context.Context, p string) (files.Details, error) {
				if p != "/srv/data" {
					t.Error(p)
				}
				d, err := disk.Stat(ctx, here)
				d.Entry.Modified += shift
				shift = c.after
				return d, err
			}}}
		locations := []api.Location{{Path: here + "/a"}, {Path: here + "/sleeping/b"}, {Path: here + "2/c"}}
		Map(t.Context(), file, conns, r, locations, false)
		if want := (api.Location{FS: "nas", Path: "/srv/data/a"}); (locations[0] == want) != c.same {
			t.Fatal(c, locations)
		}
		if locations[1].FS != "" || locations[2].FS != "" {
			t.Fatal("mapped another mount")
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	r := folders{FS: disk, remote: remoteFolder{
		stat: func(ctx context.Context, p string) (files.Details, error) {
			<-ctx.Done()
			return files.Details{}, ctx.Err()
		}}}
	locations := []api.Location{{Path: here}}
	Map(ctx, file, conns, r, locations, false)
	if locations[0].FS != "" {
		t.Fatal("mapped a slow server")
	}
}

func TestMapWakesAutomount(t *testing.T) {
	share, bin, table := t.TempDir(), t.TempDir(), t.TempDir()+"/mountinfo"
	idle := "1 0 0:1 / " + share + " rw - autofs systemd rw\n"
	probe := "#!/bin/sh\necho \"2 1 0:2 / $2 rw - nfs4 nas:/srv/data rw\" >> \"$TABLE\"\n"
	for file, text := range map[string]string{table: idle, bin + "/stat": probe} {
		if err := os.WriteFile(file, []byte(text), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv("TABLE", table)
	disk := &local.FS{}
	r := folders{FS: disk, remote: remoteFolder{stat: func(ctx context.Context, _ string) (files.Details, error) { return disk.Stat(ctx, share) }}}
	locations := []api.Location{{Path: share + "/a"}, {Path: share + "/b"}}
	Map(t.Context(), table, []api.Connection{{ID: "nas", Kind: api.EasyFile, Address: "nas"}}, r, locations, false)
	if locations[0] != (api.Location{FS: "nas", Path: "/srv/data/a"}) || locations[1].FS != "nas" {
		t.Fatal(locations)
	}
	if text, _ := os.ReadFile(table); strings.Count(string(text), "nfs4") != 1 {
		t.Fatalf("woken more than once: %s", text)
	}
	if err := os.WriteFile(table, []byte(idle), 0600); err != nil {
		t.Fatal(err)
	}
	removal := api.JobSpec{Kind: api.Delete, Sources: []api.Location{{Path: share + "/a"}}}
	aliases, _ := Aliases(t.Context(), table, []api.Connection{{ID: "nas", Kind: api.EasyFile, Address: "nas"}}, removal, removal)
	if len(aliases) != 1 || aliases[0] != locations[0] || removal.Sources[0].FS != "" {
		t.Fatal(aliases, removal)
	}
}

func TestNFSProbeSharedUntilStatReturns(t *testing.T) {
	dir := t.TempDir()
	line := fmt.Sprintf("1 0 0:1 / %s/share rw - nfs nas:/srv/data rw\n", dir)
	table := dir + "/mountinfo"
	if err := os.WriteFile(table, []byte(line), 0600); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}, 1), make(chan struct{})
	var calls atomic.Int32
	info := files.Details{Entry: files.Entry{Kind: files.Dir}, Inode: 20}
	r := folders{
		remote: remoteFolder{stat: func(context.Context, string) (files.Details, error) {
			calls.Add(1)
			return info, nil
		}},
		FS: remoteFolder{stat: func(context.Context, string) (files.Details, error) {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-release
			return info, nil
		}},
	}
	conn := []api.Connection{{ID: "nas", Kind: api.EasyFile, Address: "nas"}}
	lookup := func(ctx context.Context) string {
		locations := []api.Location{{Path: dir + "/share/file"}}
		Map(ctx, table, conn, r, locations, false)
		return locations[0].FS
	}
	done := make(chan string, 1)
	go func() { done <- lookup(t.Context()) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		close(release)
		t.Fatal("local stat did not start")
	}
	for range 3 {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
		got := lookup(ctx)
		cancel()
		if got != "" {
			t.Error("timed out caller used an unverified mount")
		}
	}
	close(release)
	if fs := <-done; fs != "nas" || calls.Load() != 1 {
		t.Fatalf("first caller got %q after %d probes", fs, calls.Load())
	}
	if fs := lookup(t.Context()); fs != "nas" || calls.Load() != 2 {
		t.Fatal("completed probe was cached")
	}
}

func TestMapResolvesLinksOnTheClient(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(root+"/inside", 0700); err != nil {
		t.Fatal(err)
	}
	for name, dest := range map[string]string{"local": t.TempDir(), "alias": "inside"} {
		if err := os.Symlink(dest, root+"/"+name); err != nil {
			t.Fatal(err)
		}
	}
	table := root + "/mounts"
	if err := os.WriteFile(table, []byte("1 0 0:7 / "+root+" rw - nfs nas:/data rw\n"), 0600); err != nil {
		t.Fatal(err)
	}
	disk := &local.FS{}
	r := folders{FS: disk, remote: remoteFolder{stat: func(ctx context.Context, p string) (files.Details, error) { return disk.Stat(ctx, root) }}}
	paths := []api.Location{{Path: root + "/local/draft"}, {Path: root + "/alias/draft"}}
	connections := []api.Connection{{ID: "nas", Kind: api.EasyFile, Address: "nas"}}
	Map(t.Context(), table, connections, r, paths, false)
	if paths[0].FS != "" || paths[1] != (api.Location{FS: "nas", Path: "/data/inside/draft"}) {
		t.Fatal(paths)
	}
	for name, want := range map[string]api.Location{
		"local": {Path: root + "/local"},
		"alias": {FS: "nas", Path: "/data/inside"},
	} {
		source := api.Location{Path: root + "/" + name}
		locations := []api.Location{source, source}
		Map(t.Context(), table, connections, r, locations, true)
		if locations[0] != (api.Location{FS: "nas", Path: "/data/" + name}) || locations[1] != want {
			t.Errorf("source and folder %s mapped to %v", name, locations)
		}
	}
}
