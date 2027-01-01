package remote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

var _ files.FS = (*Client)(nil)

func query(path string) url.Values { return url.Values{"path": {path}} }
func number(n int64) string        { return strconv.FormatInt(n, 10) }

func validName(name string) bool {
	return name != "" && name != "." && !strings.Contains(name, "/") && local.ValidPath("/"+name)
}

func validStat(p, name string) bool {
	return validName(name) || name == "/" && path.Clean(p) == "/"
}

func (c *Client) Listing(ctx context.Context, path string) (api.Listing, error) {
	return c.listing(ctx, path, query(path))
}

func (c *Client) ListCompare(ctx context.Context, dir string) ([]files.Entry, error) {
	q := query(dir)
	q.Set("compare", "1")
	list, err := c.listing(ctx, dir, q)
	if err == nil {
		err = local.CheckTree(dir, list.Entries)
	}
	return list.Entries, err
}

func (c *Client) listing(ctx context.Context, path string, q url.Values) (api.Listing, error) {
	var l api.Listing
	if err := c.JSON(ctx, "GET", "list", q, nil, &l); err != nil {
		return api.Listing{}, err
	}
	for _, entry := range l.Entries {
		if !validName(entry.Name) {
			return api.Listing{}, &files.Error{Code: files.Invalid, Path: path}
		}
	}
	return l, nil
}

func (c *Client) List(ctx context.Context, path string) ([]files.Entry, error) {
	l, err := c.Listing(ctx, path)
	return l.Entries, err
}

func (c *Client) Space(ctx context.Context, path string) (files.Space, error) {
	var space files.Space
	err := c.JSON(ctx, "GET", "space", query(path), nil, &space)
	return space, err
}

func (c *Client) Stat(ctx context.Context, path string) (files.Details, error) {
	return c.stat(ctx, path, query(path))
}

func (c *Client) ComparisonRoot(ctx context.Context, path string) (files.Details, error) {
	q := query(path)
	q.Set("compare", "1")
	return c.stat(ctx, path, q)
}

func (c *Client) stat(ctx context.Context, path string, q url.Values) (files.Details, error) {
	var d files.Details
	err := c.JSON(ctx, "GET", "stat", q, nil, &d)
	if err == nil && !validStat(path, d.Entry.Name) {
		return files.Details{}, &files.Error{Code: files.Invalid, Path: path}
	}
	return d, err
}

func (c *Client) Stats(ctx context.Context, paths []string) ([]files.StatResult, error) {
	var reply []api.StatResult
	if err := c.JSON(ctx, "POST", "stats", nil, map[string][]string{"paths": paths}, &reply); err != nil {
		return nil, err
	}
	if len(reply) != len(paths) {
		return nil, &files.Error{Code: files.Invalid}
	}
	out := make([]files.StatResult, len(paths))
	for i, item := range reply {
		if e := item.Error; e != nil && item.Details == nil && checkError(e) {
			out[i].Err = &files.Error{Code: e.Code, Path: e.Path, Err: errors.New(e.Message)}
		} else if item.Details != nil && item.Error == nil && validStat(paths[i], item.Details.Entry.Name) {
			out[i].Details = *item.Details
		} else {
			return nil, &files.Error{Code: files.Invalid}
		}
	}
	return out, nil
}

type interruption struct {
	offset   int64
	at       time.Time
	attempts int
}

type stream struct {
	io.ReadCloser
	ctx    context.Context
	client *Client
	path   string
	offset int64
	err    error
}

func (r *stream) Read(p []byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	n, err := r.ReadCloser.Read(p)
	r.offset += int64(n)
	if err == nil {
		return n, nil
	}
	switch {
	case err == io.EOF:
		r.client.cutsMu.Lock()
		delete(r.client.cuts, r.path)
		r.client.cutsMu.Unlock()
		r.err = err
	case r.ctx.Err() == nil && r.repeatedCut():
		r.err = &files.Error{Code: files.Internal, Path: r.path,
			Err: fmt.Errorf("read stopped three times at byte %d: %w", r.offset, err)}
	default:
		r.err = offline(r.ctx, err)
	}
	return n, r.err
}

// Each new stream already received a successful reply from the machine.
func (r *stream) repeatedCut() bool {
	c := r.client
	c.cutsMu.Lock()
	defer c.cutsMu.Unlock()
	cut := c.cuts[r.path]
	if cut.offset != r.offset || time.Since(cut.at) > 2*time.Minute {
		cut = interruption{offset: r.offset}
	}
	cut.attempts++
	if cut.attempts >= 3 {
		delete(c.cuts, r.path)
		return true
	}
	if c.cuts == nil || len(c.cuts) >= 256 {
		c.cuts = make(map[string]interruption)
	}
	cut.at = time.Now()
	c.cuts[r.path] = cut
	return false
}

const SnapshotLimit = 1<<20 - 1

func ETag(size, modified int64) string { return fmt.Sprintf("\"%x-%x\"", size, modified) }

func (c *Client) OpenSnapshot(ctx context.Context, p string, e files.Entry) (io.ReadCloser, error) {
	match := ETag(e.Size, e.Modified)
	resp, err := c.request(ctx, "GET", "content", query(p), nil, 0, match)
	if err != nil {
		return nil, err
	}
	if resp.Header.Get("ETag") != match || resp.ContentLength != e.Size {
		resp.Body.Close()
		return nil, &files.Error{Code: files.Changed, Path: p, Err: errors.New("file changed after scan")}
	}
	return &stream{ReadCloser: resp.Body, ctx: ctx, client: c, path: p}, nil
}

func (c *Client) Open(ctx context.Context, path string, offset int64) (io.ReadCloser, error) {
	if offset < 0 {
		return nil, &files.Error{Code: files.Invalid, Path: path}
	}
	resp, err := c.request(ctx, "GET", "content", query(path), nil, offset, "")
	if err != nil {
		return nil, err
	}
	partial := resp.StatusCode == http.StatusPartialContent &&
		strings.HasPrefix(resp.Header.Get("Content-Range"), "bytes "+number(offset)+"-")
	if offset > 0 && resp.StatusCode != 416 && !partial {
		resp.Body.Close()
		return nil, &files.Error{Code: files.Changed, Path: path, Err: errors.New("source range changed")}
	}
	return &stream{ReadCloser: resp.Body, ctx: ctx, client: c, path: path, offset: offset}, nil
}

type UploadReader struct{ io.Reader }

func (r UploadReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err != nil && err != io.EOF {
		err = files.Wrap("", err)
	}
	return n, err
}

type upload struct {
	UploadReader
	failure error
	close   func()
}

func (u *upload) Read(p []byte) (int, error) {
	n, err := u.UploadReader.Read(p)
	if err != nil && err != io.EOF {
		u.failure = err
	}
	return n, err
}

func (u *upload) Close() error {
	u.close()
	return nil
}

func (c *Client) Put(ctx context.Context, path string, r io.Reader, o files.PutOptions) error {
	if o.Offset < 0 || (o.Size >= 0 && o.Offset > o.Size) || (o.Offset > 0 && o.Part == "") {
		return &files.Error{Code: files.Invalid, Path: path}
	}
	q := query(path)
	if o.Size >= 0 {
		q.Set("size", number(o.Size))
	}
	if o.Part != "" {
		q.Set("part", o.Part)
		q.Set("offset", number(o.Offset))
	}
	if o.Stage != "" {
		q.Set("stage", o.Stage)
	}
	if o.Sync {
		q.Set("sync", "1")
	}
	if o.Replace {
		q.Set("replace", files.Replacement(ctx, true))
	}
	if o.Mode != nil {
		q.Set("mode", number(int64(*o.Mode)))
	}
	if o.Modified != nil {
		q.Set("modified", number(*o.Modified))
	}
	closed := make(chan struct{})
	body := &upload{UploadReader: UploadReader{r}, close: sync.OnceFunc(func() { close(closed) })}
	resp, err := c.request(ctx, "PUT", "content", q, body, 0, "")
	if err != nil {
		// The other side can give up while a damaged disk still searches for the data.
		select {
		case <-closed:
			if body.failure != nil {
				return body.failure
			}
		case <-ctx.Done():
		}
		return err
	}
	defer resp.Body.Close()
	if o.StoredETag != nil {
		*o.StoredETag = resp.Header.Get("EasyFile-ETag")
	}
	_, err = io.Copy(io.Discard, io.LimitReader(resp.Body, 65536))
	if err != nil {
		return offline(ctx, err)
	}
	return nil
}

func (c *Client) Partial(ctx context.Context, path, part string) (int64, error) {
	var p struct {
		Size int64 `json:"size"`
	}
	q := query(path)
	q.Set("part", part)
	err := c.JSON(ctx, "GET", "partial", q, nil, &p)
	return p.Size, err
}

func (c *Client) TrimPartial(ctx context.Context, path, part string, keep int64) error {
	q := query(path)
	q.Set("part", part)
	q.Set("keep", number(keep))
	return c.JSON(ctx, "DELETE", "partial", q, nil, nil)
}

func (c *Client) DropPartial(ctx context.Context, path, part string) error {
	q := query(path)
	q.Set("part", part)
	return c.JSON(ctx, "DELETE", "partial", q, nil, nil)
}

func (c *Client) Mkdir(ctx context.Context, path string, mode uint32) error {
	return c.JSON(ctx, "POST", "mkdir", nil, map[string]any{"path": path, "mode": mode}, nil)
}

func (c *Client) Symlink(ctx context.Context, target, path string) error {
	return c.JSON(ctx, "POST", "symlink", nil, map[string]string{"path": path, "target": target}, nil)
}

func (c *Client) ReplaceSymlink(ctx context.Context, target, path string) error {
	body := map[string]any{"path": path, "target": target, "replace": files.Replacement(ctx, true)}
	return c.JSON(ctx, "POST", "symlink", nil, body, nil)
}

func (c *Client) Rename(ctx context.Context, from, to string, replace bool) error {
	body := map[string]any{"from": from, "to": to, "replace": files.Replacement(ctx, replace), "identity": files.Identity(ctx)}
	return c.JSON(ctx, "POST", "rename", nil, body, nil)
}

func (c *Client) Remove(ctx context.Context, path string) error {
	q := query(path)
	if seen := files.Identity(ctx); seen != "" {
		q.Set("identity", seen)
	}
	return c.JSON(ctx, "DELETE", "entry", q, nil, nil)
}

func (c *Client) SetAttributes(ctx context.Context, path string, a files.Attributes) error {
	return c.JSON(ctx, "POST", "attributes", nil, struct {
		Path     string `json:"path"`
		Identity string `json:"identity,omitempty"`
		files.Attributes
	}{path, files.Identity(ctx), a}, nil)
}
