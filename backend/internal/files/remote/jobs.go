package remote

import (
	"context"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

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

func (c *Client) Trash(ctx context.Context, p string) (id string, err error) {
	var job api.Job
	// Another job there can replace the file before this one gets its turn.
	spec := api.JobSpec{Kind: api.Trash, Sources: []api.Location{{Path: p}}, Identity: files.Replacement(ctx, true)}
	request := url.Values{"request": {files.Request(ctx) + p}}
	// Without the id in the reply the order could not be cancelled.
	if err := c.JSON(context.WithoutCancel(ctx), "POST", "jobs", request, spec, &job); err != nil {
		return "", err
	}
	endpoint := "jobs/" + job.ID
	drop := func() {
		stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		c.JSON(stop, "POST", endpoint+"/cancel", nil, nil, nil)
	}
	defer func() {
		if files.CodeOf(err) == files.Offline {
			// The next call joins this order. A new one would not wait for a job that ends during the outage.
			context.AfterFunc(ctx, drop)
		} else if job.Finished == 0 {
			drop()
		}
	}()
	for job.Finished == 0 {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
		if err := c.JSON(ctx, "GET", endpoint, nil, nil, &job); err != nil {
			return "", err
		}
	}
	if len(job.Errors) != 0 {
		return "", &files.Error{Code: job.Errors[0].Code, Path: p}
	}
	if job.State != api.Done {
		return "", &files.Error{Code: files.Unfinished, Path: p}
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

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for !utf8.RuneStart(s[n]) {
		n--
	}
	return strings.Clone(s[:n])
}

func checkError(e *api.Error) bool {
	switch e.Code {
	case files.Invalid, files.Unauthorized, files.Denied, files.NotFound, files.Exists, files.Changed, files.TooLarge, files.NotEmpty, files.Mounted,
		files.NoTrash, files.Unfinished, files.Uncertain, files.Busy, files.Unsupported, files.NoSpace, files.Offline, files.NeedsCode, files.WrongCode,
		files.NeedsPassword, files.UnknownHost, files.HostKeyChanged, files.UpdateNeeded, files.Internal:
		e.Message, e.Path = clip(e.Message, 1<<10), clip(e.Path, 4<<10)
		return true
	}
	return false
}

func checkJob(job *api.Job) bool {
	switch job.Kind {
	case api.Copy, api.Sync, api.Move, api.Delete, api.Trash, api.Pack, api.Unpack:
	default:
		return false
	}
	switch job.State {
	case api.Scanning, api.Running, api.Asking, api.Waiting, api.Paused:
		if job.Finished != 0 {
			return false
		}
	case api.Done, api.Failed, api.Cancelled:
		if job.Finished <= 0 {
			return false
		}
	default:
		return false
	}
	if job.ID == "" || len(job.ID) > 255 || strings.ContainsAny(job.ID, "/\\.") ||
		min(job.Bytes.Done, job.Bytes.Total, job.Files.Done, job.Files.Total, job.Speed, job.ErrorCount, job.ConflictCount) < 0 {
		return false
	}
	for i := range job.Errors {
		if !checkError(&job.Errors[i]) {
			return false
		}
	}
	known := func(k files.Kind) bool {
		return k == files.Dir || k == files.File || k == files.Link || k == files.Other
	}
	for _, c := range job.Conflicts {
		for _, e := range []files.Entry{c.Source, c.Dest} {
			if !known(e.Kind) || e.TargetKind != "" && !known(e.TargetKind) || e.Size < 0 {
				return false
			}
		}
	}
	if job.Errors == nil {
		job.Errors = []api.Error{}
	}
	if job.Conflicts == nil {
		job.Conflicts = []api.Conflict{}
	}
	if job.Sources == nil {
		job.Sources = []api.Location{}
	}
	job.Current = clip(job.Current, 4<<10)
	return true
}
