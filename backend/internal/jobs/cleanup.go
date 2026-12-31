package jobs

import (
	"context"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
	"github.com/jiri-one/easyfile/backend/internal/operations"
)

func (m *Manager) cleanParts(r record) {
	if !r.Planned || r.Spec.Dest == nil || r.Undo != nil || r.Remote != nil || m.ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(m.ctx, 2*time.Second)
	defer cancel()
	if r.Spec.Dest.FS == api.PeerFS {
		client := remote.New(*r.Spec.Peer)
		defer client.Close()
		operations.CleanParts(ctx, client, r.Spec, r.Job.ID, r.Names)
	} else if disk, err := (orderedPlaces{m, r.Keys}).Resolve(ctx, *r.Spec.Dest); err == nil {
		operations.CleanParts(ctx, disk, r.Spec, r.Job.ID, r.Names)
	}
}
