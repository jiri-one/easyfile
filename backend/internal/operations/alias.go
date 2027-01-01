package operations

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"net/url"
	"path"
	"strings"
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
	if t.parent != nil {
		// Move roots exclude source mounts, so only a new target mount can join distinct folders.
		_, mounts := t.place().(files.Syncer)
		parent, child := t.parent.existing, t.existing
		if t.entry.Kind != files.Dir || mounts && child.Device != 0 && child.Device == parent.Device &&
			child.Mount == parent.Mount && (child.Mount != "" || child.Mounted == "") {
			return nil
		}
	}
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
	err := p.probeFolders(t, pair)
	p.checked[pair] = err
	return err
}

func probeName(jobID, folder string) string {
	if jobID == "" {
		jobID = rand.Text()
	}
	sum := sha256.Sum256([]byte(jobID + "\x00" + folder))
	return "easyfile-probe-" + base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:16])
}

func (p *plan) probeFolders(t *item, pair folderPair) (err error) {
	ctx := p.ctx
	token := probeName(p.options.JobID, pair.target)
	name := token
	var remove func(context.Context) error
	if p.spec.Dest.FS == api.PeerFS {
		client, ok := p.dest.(*remote.Client)
		if !ok {
			return invalid(t.target())
		}
		// A push may create a partial beside a selected file but cannot remove a sibling.
		file := t.target()
		if t.entry.Kind == files.Dir {
			file = join(file, "easyfile")
		}
		var reply struct {
			Name string `json:"name"`
		}
		q := url.Values{"path": {file}, "part": {token}}
		err = client.JSON(ctx, "PUT", "partial", q, nil, &reply)
		name = reply.Name
		remove = func(c context.Context) error { return client.DropPartial(c, file, token) }
	} else {
		marker := join(pair.target, name)
		err = p.dest.Mkdir(ctx, marker, 0700)
		if err != nil {
			// A crash or lost reply can leave this job's marker in the target.
			if d, e := p.dest.Stat(ctx, marker); e == nil {
				if d.Entry.Kind != files.Dir {
					return err
				}
				err = nil
			}
		}
		remove = func(c context.Context) error { return p.dest.Remove(files.WithIdentity(c, files.AnyDir), marker) }
	}
	if err != nil && files.CodeOf(err) != files.Offline {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if e := remove(cleanup); e != nil && files.CodeOf(e) != files.NotFound {
			err = e
		}
	}()
	if err != nil {
		return err
	}
	if p.spec.Dest.FS == api.PeerFS && (!validName(name) || !strings.HasSuffix(name, "."+token+".part")) {
		return invalid(t.target())
	}
	return checkSource(ctx, t.place(), t.source(), pair.source.Path, name)
}

func checkSource(ctx context.Context, reader files.FS, anchor api.Location, folder, name string) error {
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
	_, err := reader.Stat(ctx, join(folder, name))
	if files.CodeOf(err) == files.NotFound {
		return nil
	}
	if err == nil {
		return invalid(anchor.Path)
	}
	return err
}
