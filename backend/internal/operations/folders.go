package operations

import (
	"errors"
	"net/url"
	"os"
	"path"

	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
)

type Folder struct {
	Device uint64 `json:"device"`
	Inode  uint64 `json:"inode"`
}

func (p *plan) rememberFolder(key, name string, info files.Details, err error) error {
	folder := Folder{Device: info.Device, Inode: info.Inode}
	if old, ok := p.options.Folders[key]; ok && (files.CodeOf(err) == files.NotFound || err == nil && folder != old) {
		return &files.Error{Code: files.Offline, Path: name, Err: errors.New("waiting for the original disk or folder")}
	}
	if err != nil {
		return err
	}
	if p.conflicts.Folders == nil {
		p.conflicts.Folders = make(map[string]Folder)
	}
	p.conflicts.Folders[key] = folder
	return nil
}

func (p *plan) destination(name string, info files.Details, err error) error {
	if err == nil && info.Entry.Kind == files.Link && info.Entry.TargetKind == files.Dir {
		if _, ok := p.dest.(*local.FS); ok {
			info, err = DirectoryID(name)
		}
	}
	if err := p.rememberFolder(name, name, info, err); err != nil {
		return err
	}
	if p.disks == nil {
		p.disks = make(map[uint64]string)
	}
	if _, ok := p.disks[info.Device]; !ok {
		p.disks[info.Device] = name
	}
	return nil
}

func DirectoryID(name string) (files.Details, error) {
	var d files.Details
	raw := local.Decode(name)
	info, err := os.Stat(raw)
	if err == nil {
		local.Identify(&d, info, nil, raw)
	}
	return d, files.Wrap(name, err)
}

func (p *plan) parents(id string, group *sourceGroup, found []files.StatResult) error {
	prefix := id + "\x00"
	seen := make(map[string]bool)
	var parents, selected []string
	for i, src := range group.paths {
		name := path.Dir(src)
		key := prefix + name
		if _, ok := p.conflicts.Folders[key]; ok || seen[name] {
			continue
		}
		if _, old := p.options.Folders[key]; !old && found[i].Details.Device == 0 {
			continue
		}
		seen[name] = true
		parents = append(parents, name)
		selected = append(selected, src)
	}
	if len(parents) == 0 {
		return nil
	}
	var results []files.StatResult
	switch place := group.place.(type) {
	case *remote.Client:
		for batch := range files.StatBatches(selected) {
			var folders []*Folder
			err := place.JSON(p.ctx, "POST", "stats", url.Values{"parents": {"1"}}, map[string][]string{"paths": batch}, &folders)
			if err != nil {
				return err
			}
			if len(folders) != len(batch) {
				return invalid(batch[0])
			}
			for _, f := range folders {
				if f == nil {
					results = append(results, files.StatResult{Err: os.ErrNotExist})
				} else {
					results = append(results, files.StatResult{Details: files.Details{Device: f.Device, Inode: f.Inode}})
				}
			}
		}
	case *local.FS:
		for _, name := range parents {
			d, err := DirectoryID(name)
			results = append(results, files.StatResult{Details: d, Err: err})
		}
	default:
		var err error
		results, err = files.Stats(p.ctx, group.place, parents)
		if err != nil {
			return err
		}
	}
	for i, name := range parents {
		r := results[i]
		if err := p.rememberFolder(prefix+name, name, r.Details, r.Err); err != nil {
			return err
		}
	}
	return nil
}
