package server

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"path"
	"sync"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
)

type diskSession struct{}

type heldDisk struct {
	disk    files.Disk
	owner   string
	session context.Context
	flushes int
	expiry  *time.Timer
	stop    func() bool
}

type diskTable struct {
	mu   sync.Mutex
	held map[string]*heldDisk
}

const diskLifetime = 5 * time.Minute

func (t *diskTable) drop(id string, d *heldDisk, unused bool) {
	t.mu.Lock()
	if t.held[id] != d || unused && d.flushes > 0 {
		t.mu.Unlock()
		return
	}
	delete(t.held, id)
	d.expiry.Stop()
	d.stop()
	t.mu.Unlock()
	d.disk.Close()
}

func (t *diskTable) close() {
	t.mu.Lock()
	all := t.held
	t.held = nil
	for _, d := range all {
		d.expiry.Stop()
		d.stop()
	}
	t.mu.Unlock()
	for _, d := range all {
		d.disk.Close()
	}
}

func (t *diskTable) keep(session context.Context, owner string, disk files.Disk) (any, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	count := 0
	for _, d := range t.held {
		if d.owner == owner {
			count++
		}
	}
	if count >= remote.DiskLimit || len(t.held) >= 4*remote.DiskLimit {
		disk.Close()
		return nil, &files.Error{Code: files.Offline, Err: errors.New("too many open disks")}
	}
	if t.held == nil {
		t.held = make(map[string]*heldDisk)
	}
	id := rand.Text()
	d := &heldDisk{disk: disk, session: session, owner: owner}
	d.stop = context.AfterFunc(session, func() { t.drop(id, d, false) })
	d.expiry = time.AfterFunc(diskLifetime, func() { t.drop(id, d, true) })
	t.held[id] = d
	return map[string]string{"id": id}, nil
}

func (s *Server) syncFolder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		api.Location
		ID          string
		Open, Close bool
	}
	if !decode(w, r, &req) {
		return
	}
	ctx := r.Context()
	session, _ := ctx.Value(diskSession{}).(context.Context)
	if session == nil {
		session = context.Background()
	}
	owner := Machine(ctx)
	if req.ID != "" {
		if req.Open || req.Path != "" || req.FS != "" {
			writeError(w, invalid)
			return
		}
		s.disks.mu.Lock()
		d := s.disks.held[req.ID]
		if d == nil || d.owner != owner || d.session != session || session.Err() != nil {
			s.disks.mu.Unlock()
			writeError(w, &files.Error{Code: files.NotFound})
			return
		}
		if req.Close {
			s.disks.mu.Unlock()
			s.disks.drop(req.ID, d, false)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		d.flushes++
		s.disks.mu.Unlock()
		err := d.disk.Flush(ctx)
		s.disks.mu.Lock()
		d.flushes--
		d.expiry.Reset(diskLifetime)
		s.disks.mu.Unlock()
		if errors.Is(err, files.ErrDiskChanged) {
			err = &files.Error{Code: files.NotFound}
		}
		respond(w, nil, err)
		return
	}
	if req.Close || !local.ValidPath(req.Path) {
		writeError(w, invalid)
		return
	}
	req.Path = path.Clean(req.Path)
	place, err := s.Resolve(ctx, req.Location)
	if err != nil {
		writeError(w, err)
		return
	}
	opener, ok := place.(files.Syncer)
	if !ok {
		writeError(w, errors.ErrUnsupported)
		return
	}
	disk, err := opener.OpenDisk(ctx, req.Path)
	if err != nil {
		writeError(w, err)
		return
	}
	if !req.Open {
		defer disk.Close()
		respond(w, nil, disk.Flush(ctx))
		return
	}
	reply, err := s.disks.keep(session, owner, disk)
	respond(w, reply, err)
}
