package mount

import (
	"context"
	"fmt"
	"os"
	"strings"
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
	for _, different := range []bool{false, true} {
		r := folders{FS: disk, remote: remoteFolder{
			stat: func(ctx context.Context, p string) (files.Details, error) {
				if p != "/srv/data" {
					t.Error(p)
				}
				d, err := disk.Stat(ctx, here)
				if different {
					d.Entry.Modified++
				}
				return d, err
			}}}
		locations := []api.Location{{Path: here + "/a"}, {Path: here + "/sleeping/b"}, {Path: here + "2/c"}}
		Map(t.Context(), file, conns, r, locations)
		if different && locations[0].FS != "" ||
			!different && locations[0] != (api.Location{FS: "nas", Path: "/srv/data/a"}) {
			t.Fatal(locations)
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
	Map(ctx, file, conns, r, locations)
	if locations[0].FS != "" {
		t.Fatal("mapped a slow server")
	}
}
