// Package files defines how EasyFile sees a place with files: the local disk,
// another machine with EasyFile, an SFTP server or an FTP server.
package files

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"strings"
)

type Kind string

const (
	File  Kind = "file"
	Dir   Kind = "dir"
	Link  Kind = "link"
	Other Kind = "other"
)

type Entry struct {
	Name       string `json:"name"`
	Kind       Kind   `json:"kind"`
	Size       int64  `json:"size"`
	Modified   int64  `json:"modified"`
	Mode       uint32 `json:"mode"`
	Target     string `json:"target,omitempty"`
	TargetKind Kind   `json:"targetKind,omitempty"`
}

type Details struct {
	Real    string `json:"real,omitempty"`
	Mount   string `json:"mount,omitempty"`
	FSType  string `json:"fsType,omitempty"`
	Entry   Entry  `json:"entry"`
	Owner   string `json:"owner"`
	Group   string `json:"group"`
	ETag    string `json:"etag,omitempty"`
	Device  uint64 `json:"device,omitempty"`
	Inode   uint64 `json:"inode"`
	Mounted string `json:"mounted,omitempty"`
}

func (d Details) Identity() string {
	if d.ETag != "" {
		return d.ETag
	}
	e := d.Entry
	if e.Kind == Dir {
		return fmt.Sprintf("dir-%x-%x", d.Device, d.Inode)
	}
	return fmt.Sprintf("%s-%x-%x-%x-%s", e.Kind, d.Inode, e.Size, e.Modified, e.Target)
}

func (d Details) MatchesIdentity(want string) bool {
	if d.Identity() == want {
		return true
	}
	// A hard link gains a change time in its tag when the other names disappear.
	i := strings.LastIndexByte(d.ETag, '-')
	return i >= 0 && d.ETag[:i+1] == want && strings.Count(want, "-") >= 4
}

type replacementKey struct{}

func WithReplacement(ctx context.Context, tag string) context.Context {
	if tag == "" || tag == "1" || tag == "*" {
		return ctx
	}
	return context.WithValue(ctx, replacementKey{}, tag)
}

func Replacement(ctx context.Context, replace bool) string {
	if !replace {
		return ""
	}
	if tag, ok := ctx.Value(replacementKey{}).(string); ok {
		return tag
	}
	return "*"
}

type identityKey struct{}

// AnyDir is an identity that every folder has.
const AnyDir = "dir"

// WithIdentity makes a late Trash, Remove, Rename or SetAttributes leave newer files alone. SFTP and FTP servers ignore it.
func WithIdentity(ctx context.Context, tag string) context.Context {
	return context.WithValue(ctx, identityKey{}, tag)
}

func Identity(ctx context.Context) string {
	tag, _ := ctx.Value(identityKey{}).(string)
	return tag
}

type requestKey struct{}

// WithRequest lets a call repeated after an outage join the order it left on another machine.
func WithRequest(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestKey{}, id)
}

func Request(ctx context.Context) string {
	if id, ok := ctx.Value(requestKey{}).(string); ok {
		return id
	}
	return rand.Text()
}

type Space struct {
	Mount string `json:"mount"`
	Type  string `json:"type"`
	Free  int64  `json:"free"`
	Total int64  `json:"total"`
}

type Attributes struct {
	Modified *int64  `json:"modified,omitempty"`
	Mode     *uint32 `json:"mode,omitempty"`
}

type PutOptions struct {
	Attributes
	StoredETag *string
	Replace    bool
	Sync       bool
	Size       int64
	Part       string
	Stage      string
	Offset     int64
}

func (o PutOptions) ValidStage() bool {
	return o.Stage == "" || o.Part == "" && len(o.Stage) == 32 && strings.Trim(o.Stage, "0123456789abcdef") == ""
}

type Syncer interface {
	OpenDisk(context.Context, string) (Disk, error)
}

type PartialTrimmer interface {
	TrimPartial(context.Context, string, string, int64) error
}

type Disk interface {
	Flush(context.Context) error
	Close() error
}

// FS takes absolute paths with "/" separators and returns errors that carry a
// Code. Only List and Open follow a link in the last element of their path.
type FS interface {
	List(ctx context.Context, dir string) ([]Entry, error)
	Stat(ctx context.Context, path string) (Details, error)
	Open(ctx context.Context, path string, offset int64) (io.ReadCloser, error)
	// Put writes a file beside its target and renames it when it is complete.
	Put(ctx context.Context, path string, r io.Reader, o PutOptions) error
	// Partial returns the size of the unfinished file, 0 when there is none.
	Partial(ctx context.Context, path, part string) (int64, error)
	DropPartial(ctx context.Context, path, part string) error
	Mkdir(ctx context.Context, path string, mode uint32) error
	Symlink(ctx context.Context, target, path string) error
	Rename(ctx context.Context, from, to string, replace bool) error
	// Remove deletes one file, link or empty folder.
	Remove(ctx context.Context, path string) error
	SetAttributes(ctx context.Context, path string, a Attributes) error
	Space(ctx context.Context, path string) (Space, error)
}
