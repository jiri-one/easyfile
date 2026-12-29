package remote

import (
	"context"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/files"
)

// DiskLimit bounds the disks that one machine can keep open on another.
const DiskLimit = 32

type disk struct {
	client *Client
	id     string
}

func (c *Client) OpenDisk(ctx context.Context, path string) (files.Disk, error) {
	var reply struct {
		ID string `json:"id"`
	}
	err := c.JSON(ctx, "POST", "sync", nil, map[string]any{"open": true, "path": path}, &reply)
	if err != nil {
		return nil, err
	}
	if reply.ID == "" || len(reply.ID) > 128 {
		return nil, &files.Error{Code: files.UpdateNeeded}
	}
	return &disk{client: c, id: reply.ID}, nil
}

func (d *disk) Flush(ctx context.Context) error {
	err := d.client.JSON(ctx, "POST", "sync", nil, map[string]string{"id": d.id}, nil)
	if files.CodeOf(err) == files.NotFound {
		return files.ErrDiskChanged
	}
	return err
}

func (d *disk) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return d.client.JSON(ctx, "POST", "sync", nil, map[string]any{"id": d.id, "close": true}, nil)
}
