package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/peer"
)

type Client struct {
	target    api.Peer
	transport *http.Transport
	current   atomic.Pointer[string]
	batches   atomic.Bool
	find      func(context.Context, string) string
	observe   func(error)
	mu        sync.Mutex
	retry     time.Time
	cutsMu    sync.Mutex
	cuts      map[string]interruption
}

func New(target api.Peer) *Client {
	return &Client{target: target, transport: &http.Transport{
		DialContext: dial, TLSClientConfig: peer.ClientTLS(target.Key),
		TLSHandshakeTimeout: 5 * time.Second, IdleConnTimeout: 25 * time.Second,
		MaxIdleConnsPerHost: 32, ExpectContinueTimeout: time.Second,
		MaxResponseHeaderBytes: 64 << 10, DisableCompression: true,
	}}
}

func (c *Client) Key() string { return c.target.Key }

func (c *Client) Close() error {
	c.transport.CloseIdleConnections()
	return nil
}

// lostReply marks a request that may have been carried out although its outcome never came.
type lostReply struct{ error }

func (e lostReply) Unwrap() error { return e.error }

func Lost(err error) bool {
	_, ok := errors.AsType[lostReply](err)
	return ok
}

func offline(ctx context.Context, err error) error {
	if lost, ok := errors.AsType[lostReply](err); ok {
		return lostReply{offline(ctx, lost.error)}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if coded, ok := errors.AsType[*files.Error](err); ok {
		return coded
	}
	return &files.Error{Code: files.Offline, Err: err}
}

func (c *Client) request(ctx context.Context, method, endpoint string, q url.Values,
	body io.Reader, offset int64, match string) (*http.Response, error) {
	u := url.URL{Scheme: "https", Host: c.address(), Path: "/v1/" + endpoint, RawQuery: q.Encode()}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		if body, ok := body.(io.Closer); ok {
			body.Close()
		}
		return nil, &files.Error{Code: files.Invalid}
	}
	if c.target.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.target.Token)
	}
	if endpoint != "content" {
		req.Header.Set("Accept-Encoding", Packed)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Content-Encoding", Packed)
		}
	}
	if method == "PUT" && endpoint == "content" {
		size, err := strconv.ParseInt(q.Get("size"), 10, 64)
		if err != nil || size >= 256<<10 {
			req.Header.Set("Expect", "100-continue")
		}
	}
	if match != "" {
		req.Header.Set("If-Match", match)
	}
	if offset > 0 {
		req.Header.Set("Range", "bytes="+number(offset)+"-")
	}
	resp, err := c.waitForHeaders(req, Timeout/2)
	if err != nil {
		err = offline(ctx, err)
		if c.observe != nil && ctx.Err() == nil {
			c.observe(err)
		}
		return nil, err
	}
	if resp.Header.Get("Content-Encoding") == Packed {
		resp.Body = Unpack(resp.Body, 128<<20)
	}
	if c.observe != nil {
		if resp.StatusCode == http.StatusUnauthorized {
			c.observe(&files.Error{Code: files.Unauthorized})
		} else {
			c.observe(nil)
		}
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if endpoint == "stat" || endpoint == "stats" {
			c.batches.Store(resp.Header.Get("EasyFile-Batch") == "1")
		}
		return resp, nil
	}
	defer resp.Body.Close()
	if endpoint == "checksums" && (resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed) {
		return nil, &files.Error{Code: files.UpdateNeeded}
	}
	if resp.StatusCode == http.StatusPreconditionFailed && match != "" {
		return nil, &files.Error{Code: files.Changed, Path: q.Get("path"), Err: errors.New("file changed after scan")}
	}
	if resp.StatusCode == 416 && offset > 0 && resp.Header.Get("Content-Range") == "bytes */"+number(offset) {
		resp.Body = http.NoBody
		return resp, nil
	}
	var e struct {
		Error api.Error `json:"error"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&e) != nil || e.Error.Code == "" {
		return nil, &files.Error{Code: files.Internal, Err: errors.New(resp.Status)}
	}
	if !checkError(&e.Error) {
		return nil, &files.Error{Code: files.Invalid}
	}
	return nil, &files.Error{Code: e.Error.Code, Path: e.Error.Path, Err: errors.New(e.Error.Message)}
}

func replySize(out any) int64 {
	switch out.(type) {
	case *api.Listing, *[]api.Trashed:
		return 128 << 20
	case *api.Job, *[]api.Place, *[]api.StatResult:
		return 16 << 20
	default:
		return 1 << 20
	}
}

func limitItems[T any](limit int64) *jsonv2.Unmarshalers {
	return jsonv2.UnmarshalFromFunc(func(d *jsontext.Decoder, _ *T) error {
		if kind, n := d.StackIndex(d.StackDepth()); kind == '[' && n >= limit {
			return &files.Error{Code: files.Invalid, Err: errors.New("too many items in reply")}
		}
		return errors.ErrUnsupported
	})
}

// Entries shorter than any real one would take many times more memory than their text.
func limitEntries() *jsonv2.Unmarshalers {
	const shortest = 48
	var n int64
	return jsonv2.UnmarshalFromFunc(func(d *jsontext.Decoder, _ *files.Entry) error {
		if n >= 1<<20 || d.InputOffset() < n*shortest {
			return &files.Error{Code: files.Invalid, Err: errors.New("too many items in reply")}
		}
		n++
		return errors.ErrUnsupported
	})
}

var replyLimits = jsonv2.JoinUnmarshalers(
	limitItems[api.Trashed](1<<20),
	limitItems[api.Place](1<<14),
	limitItems[api.StatResult](files.MaxStats),
	limitItems[BatchResult](BatchSize),
	limitItems[api.Location](1<<20),
	limitItems[api.Conflict](1000),
	limitItems[api.Error](101),
)

// The decoder buffers an entire unfinished string, even in an unknown field.
type valueReader struct {
	io.Reader
	decoder *jsontext.Decoder
	read    int64
}

func (r *valueReader) Read(p []byte) (int, error) {
	left := 1<<20 - (r.read - r.decoder.InputOffset())
	if left <= 0 {
		return 0, &files.Error{Code: files.Invalid, Err: errors.New("JSON value too large")}
	}
	n, err := r.Reader.Read(p[:min(int64(len(p)), left)])
	r.read += int64(n)
	return n, err
}

func decodeReply(resp *http.Response, out any, limit int64) error {
	large := &files.Error{Code: files.Invalid, Err: errors.New("JSON reply too large")}
	if resp.ContentLength > limit {
		return large
	}
	if list, ok := out.(*api.Listing); ok && resp.ContentLength > 0 {
		typicalEntryBytes := int64(80)
		if resp.Header.Get("Content-Encoding") == Packed {
			typicalEntryBytes = 16
		}
		list.Entries = make([]files.Entry, 0, min(1<<14, resp.ContentLength/typicalEntryBytes))
	}
	body := &io.LimitedReader{R: resp.Body, N: limit + 1}
	reader := &valueReader{Reader: body}
	reader.decoder = jsontext.NewDecoder(reader, jsontext.AllowDuplicateNames(true))
	err := jsonv2.UnmarshalDecode(reader.decoder, out,
		jsonv2.WithUnmarshalers(jsonv2.JoinUnmarshalers(limitEntries(), replyLimits)))
	if err == nil {
		if _, end := reader.decoder.ReadToken(); end != io.EOF {
			err = &files.Error{Code: files.Invalid, Err: errors.New("data after JSON reply")}
		}
	}
	if _, endless := errors.AsType[*http.MaxBytesError](err); endless || body.N == 0 {
		return large
	}
	return err
}

func (c *Client) JSON(ctx context.Context, method, endpoint string, q url.Values, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(Pack(data))
	}
	resp, err := c.request(ctx, method, endpoint, q, body, 0, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if endpoint == "sync" && out != nil && resp.StatusCode == http.StatusNoContent {
		return &files.Error{Code: files.UpdateNeeded}
	}
	if out == nil {
		_, err = io.Copy(io.Discard, io.LimitReader(resp.Body, 65536))
	} else {
		err = decodeReply(resp, out, replySize(out))
	}
	if err != nil {
		if _, ok := errors.AsType[*jsonv2.SemanticError](err); ok && !errors.Is(err, io.ErrUnexpectedEOF) {
			return lostReply{&files.Error{Code: files.Invalid}}
		}
		return offline(ctx, lostReply{err})
	}
	if job, ok := out.(*api.Job); ok && !checkJob(job) {
		return lostReply{&files.Error{Code: files.Invalid}}
	}
	return nil
}

func (c *Client) Info(ctx context.Context) (api.Info, error) {
	var info api.Info
	err := c.JSON(ctx, "GET", "info", nil, nil, &info)
	if err == nil && info.API != api.Version {
		err = &files.Error{Code: files.UpdateNeeded}
	}
	return info, err
}

func (c *Client) Places(ctx context.Context) ([]api.Place, error) {
	var places []api.Place
	err := c.JSON(ctx, "GET", "places", nil, nil, &places)
	return places, err
}

func (c *Client) Search(ctx context.Context, q api.Search) (io.ReadCloser, error) {
	q.Location.FS = api.Local
	data, err := json.Marshal(q)
	if err != nil {
		return nil, err
	}
	resp, err := c.request(ctx, "POST", "search", nil, bytes.NewReader(Pack(data)), 0, "")
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}
