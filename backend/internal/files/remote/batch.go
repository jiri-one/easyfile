package remote

import (
	"context"
	"errors"
	"io"
	"os"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
)

const BatchSize = 16
const SmallFile = 4096

type BatchItem struct {
	Compare  bool   `json:"compare,omitempty"`
	Path     string `json:"path"`
	Mode     uint32 `json:"mode,omitempty"`
	Modified int64  `json:"modified,omitempty"`
	Size     int64  `json:"size,omitempty"`
	Data     []byte `json:"data,omitempty"`
	Stage    string `json:"stage,omitempty"`
	Replace  string `json:"replace,omitempty"`
}

type BatchResult struct {
	OK       bool          `json:"ok,omitempty"`
	Data     []byte        `json:"data,omitempty"`
	ETag     string        `json:"etag,omitempty"`
	Entries  []files.Entry `json:"entries,omitempty"`
	Separate bool          `json:"separate,omitempty"`
	Error    *api.Error    `json:"error,omitempty"`
}

func BatchFailure(err error) *BatchResult {
	return &BatchResult{Error: &api.Error{Code: files.CodeOf(err), Message: err.Error()}}
}

func (r BatchResult) Interrupted() bool {
	return r.Error != nil && r.Error.Code == files.Offline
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
		if !r.valid(action, group[i].Size) {
			return nil, &files.Error{Code: files.Invalid, Path: group[i].Path}
		}
	}
	return reply, nil
}

func (r BatchResult) valid(action string, size int64) bool {
	if !r.OK {
		return r.Error != nil && checkError(r.Error) && !r.Separate
	}
	if r.Error != nil || r.Separate && (action != "list" || len(r.Entries) > 0) {
		return false
	}
	switch action {
	case "list":
		for _, e := range r.Entries {
			if !validName(e.Name) {
				return false
			}
		}
	case "get":
		return int64(len(r.Data)) == size
	case "put":
		return len(r.ETag) > 0 && len(r.ETag) <= 256
	}
	return true
}

func (q BatchItem) Read(ctx context.Context, place files.FS) ([]byte, error) {
	changed := &files.Error{Code: files.Changed, Path: q.Path, Err: errors.New("file changed after scan")}
	if q.Size < 0 || q.Size > SmallFile {
		return nil, &files.Error{Code: files.Invalid, Path: q.Path}
	}
	in, err := place.Open(ctx, q.Path, 0)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	file, ok := in.(*os.File)
	if !ok {
		return nil, changed
	}
	info, err := file.Stat()
	if err != nil {
		return nil, files.Wrap(q.Path, err)
	}
	if !info.Mode().IsRegular() || info.Size() != q.Size || info.ModTime().UnixNano() != q.Modified {
		return nil, changed
	}
	data := make([]byte, q.Size)
	if _, err := io.ReadFull(file, data); err != nil {
		return nil, files.Wrap(q.Path, err)
	}
	now, err := place.Stat(ctx, q.Path)
	if err != nil {
		return nil, err
	}
	e := now.Entry
	if e.Kind != files.File || e.Size != q.Size || e.Modified != q.Modified {
		return nil, changed
	}
	return data, nil
}
