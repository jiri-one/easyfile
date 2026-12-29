package remote

import (
	"context"
	"errors"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
)

const BatchSize = 16

type BatchItem struct {
	Path     string `json:"path"`
	Mode     uint32 `json:"mode,omitempty"`
	Modified int64  `json:"modified,omitempty"`
}

type BatchResult struct {
	OK       bool          `json:"ok,omitempty"`
	Entries  []files.Entry `json:"entries,omitempty"`
	Separate bool          `json:"separate,omitempty"`
	Error    *api.Error    `json:"error,omitempty"`
}

func BatchFailure(err error) *BatchResult {
	return &BatchResult{Error: &api.Error{Code: files.CodeOf(err), Message: err.Error()}}
}

func (r BatchResult) Err() error {
	if e := r.Error; e != nil {
		return &files.Error{Code: e.Code, Path: e.Path, Err: errors.New(e.Message)}
	}
	return nil
}

func BatchPeer(place files.FS) *Client {
	if c, ok := place.(*Client); ok && c.batches.Load() {
		return c
	}
	return nil
}

func (c *Client) Batch(ctx context.Context, action string, group []BatchItem) ([]BatchResult, error) {
	var reply []BatchResult
	if err := c.JSON(ctx, "POST", "batch/"+action, nil, group, &reply); err != nil {
		return nil, err
	}
	if len(reply) != len(group) {
		return nil, &files.Error{Code: files.Invalid}
	}
	for i, r := range reply {
		if r.OK == (r.Error != nil) || r.Error != nil && !checkError(r.Error) || r.Separate && (action != "list" || !r.OK) || len(r.Entries) > 0 && (action != "list" || !r.OK || r.Separate) {
			return nil, &files.Error{Code: files.Invalid}
		}
		for _, e := range r.Entries {
			if !validName(e.Name) {
				return nil, &files.Error{Code: files.Invalid, Path: group[i].Path}
			}
		}
	}
	return reply, nil
}
