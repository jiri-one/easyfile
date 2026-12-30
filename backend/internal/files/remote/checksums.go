package remote

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
)

func (c *Client) Checksums(ctx context.Context, paths []string, result func(int, string, error)) error {
	if len(paths) > files.MaxStats {
		return &files.Error{Code: files.Invalid}
	}
	body, err := json.Marshal(map[string][]string{"paths": paths})
	if err != nil {
		return err
	}
	resp, err := c.request(ctx, "POST", "checksums", nil, bytes.NewReader(Pack(body)), 0, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	lines := bufio.NewScanner(resp.Body)
	lines.Buffer(nil, 1<<20)
	i := 0
	for lines.Scan() {
		var d api.Checksum
		if i >= len(paths) || json.Unmarshal(lines.Bytes(), &d) != nil {
			return &files.Error{Code: files.Invalid}
		}
		if e := d.Error; e != nil {
			if d.SHA256 != "" || !checkError(e) {
				return &files.Error{Code: files.Invalid}
			}
			result(i, "", &files.Error{Code: e.Code, Path: paths[i], Err: errors.New(e.Message)})
		} else {
			if len(d.SHA256) != 64 {
				return &files.Error{Code: files.Invalid}
			}
			if _, err := hex.DecodeString(d.SHA256); err != nil {
				return &files.Error{Code: files.Invalid}
			}
			result(i, d.SHA256, nil)
		}
		i++
	}
	if err := lines.Err(); err != nil {
		return offline(ctx, err)
	}
	if i != len(paths) {
		return offline(ctx, io.ErrUnexpectedEOF)
	}
	return nil
}
