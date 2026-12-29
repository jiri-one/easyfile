package remote

import (
	"context"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
)

func (c *Client) WithTicket(ticket api.Ticket) *api.Peer {
	return &api.Peer{Key: c.target.Key, Address: c.address(), Token: ticket.Token}
}

func (c *Client) ListTrash(ctx context.Context) ([]api.Trashed, error) {
	var list []api.Trashed
	if err := c.JSON(ctx, "GET", "trash", nil, nil, &list); err != nil {
		return nil, err
	}
	for _, item := range list {
		if !validName(item.Name) {
			return nil, &files.Error{Code: files.Invalid}
		}
	}
	return list, nil
}

func (c *Client) Restore(ctx context.Context, ids []string) error {
	return c.JSON(ctx, "POST", "trash/restore", nil, map[string]any{"ids": ids}, nil)
}

func (c *Client) DeleteTrash(ctx context.Context, ids []string) error {
	return c.JSON(ctx, "POST", "trash/delete", nil, map[string]any{"ids": ids}, nil)
}

func (c *Client) Trash(ctx context.Context, p string) (string, error) {
	var job api.Job
	spec := api.JobSpec{Kind: api.Trash, Sources: []api.Location{{Path: p}}}
	if err := c.JSON(ctx, "POST", "jobs", nil, spec, &job); err != nil {
		return "", err
	}
	for job.Finished == 0 {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
		if err := c.JSON(ctx, "GET", "jobs/"+job.ID, nil, nil, &job); err != nil {
			return "", err
		}
	}
	if len(job.Errors) != 0 {
		return "", &files.Error{Code: job.Errors[0].Code, Path: p}
	}
	list, err := c.ListTrash(ctx)
	if err != nil {
		return "", err
	}
	var last api.Trashed
	for _, item := range list {
		if item.Path == p && item.Deleted > last.Deleted {
			last = item
		}
	}
	if last.ID == "" {
		return "", &files.Error{Code: files.NotFound, Path: p}
	}
	return last.ID, nil
}
