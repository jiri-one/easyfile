package operations

import (
	"context"
	"crypto/rand"
	"net/url"
	"path"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
)

type folderPair struct {
	source api.Location
	target string
}

func (p *plan) distinct(t *item) error {
	src, target := t.source(), t.target()
	_, localSource := t.place().(*local.FS)
	pair := folderPair{source: src, target: target}
	if t.entry.Kind != files.Dir {
		pair.source.Path = path.Dir(src.Path)
		pair.target = path.Dir(target)
	}
	if err, ok := p.checked[pair]; ok {
		return err
	}
	if p.checked == nil {
		p.checked = make(map[folderPair]error)
	}
	if sameFS(src, *p.spec.Dest) && localSource {
		if t.parent != nil && t.entry.Kind == files.Dir && t.existing.Mounted != "" {
			if err := safeDestination(t.place(), src.Path, target, files.Dir); err != nil {
				return err
			}
		}
		// Two local mounts can reach the same server under different device numbers.
		if t.existing.Inode != 0 && local.SameDevice(src.Path, pair.target) {
			p.checked[pair] = nil
			return nil
		}
	}
	// Keep the marker local so a disconnect cannot strand it on another machine.
	writer, reader := p.dest, t.place()
	create, look, anchor := pair.target, pair.source.Path, src
	if p.spec.Dest.FS == api.PeerFS || localSource {
		writer, reader = reader, writer
		create, look = look, create
		anchor = api.Location{FS: p.spec.Dest.FS, Path: target}
	}
	err := checkFolders(p.ctx, writer, reader, create, look, anchor)
	p.checked[pair] = err
	return err
}

func checkFolders(ctx context.Context, writer, reader files.FS, create, look string, anchor api.Location) (err error) {
	name := "easyfile-probe-" + rand.Text()
	marker := join(create, name)
	err = writer.Mkdir(ctx, marker, 0700)
	if err != nil && files.CodeOf(err) != files.Offline {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if e := writer.Remove(cleanup, marker); e != nil && files.CodeOf(e) != files.NotFound {
			err = e
		}
	}()
	if err != nil {
		return err
	}
	if anchor.FS == api.PeerFS {
		client, ok := reader.(*remote.Client)
		if !ok {
			return invalid(anchor.Path)
		}
		var reply struct {
			Probe *bool `json:"probe"`
		}
		q := url.Values{"path": {anchor.Path}, "probe": {name}}
		if err := client.JSON(ctx, "GET", "stat", q, nil, &reply); err != nil {
			return err
		}
		if reply.Probe == nil || *reply.Probe {
			return invalid(anchor.Path)
		}
		return nil
	}
	_, err = reader.Stat(ctx, join(look, name))
	if files.CodeOf(err) == files.NotFound {
		return nil
	}
	if err == nil {
		return invalid(anchor.Path)
	}
	return err
}
