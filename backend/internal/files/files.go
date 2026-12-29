// Package files defines how EasyFile sees a place with files: the local disk,
// another machine with EasyFile, an SFTP server or an FTP server.
package files

import (
	"context"
	"io"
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
	Entry   Entry  `json:"entry"`
	Owner   string `json:"owner"`
	Group   string `json:"group"`
	Inode   uint64 `json:"inode"`
	Mounted string `json:"mounted,omitempty"`
}

type Space struct {
	Mount string `json:"mount"`
	Type  string `json:"type"`
	Free  int64  `json:"free"`
	Total int64  `json:"total"`
}

// Attributes to set; a nil field stays as it is.
type Attributes struct {
	Modified *int64  `json:"modified,omitempty"`
	Mode     *uint32 `json:"mode,omitempty"`
}

type PutOptions struct {
	Attributes
	Replace bool
	// A new copy can use normal writeback because the original stays on disk.
	Copy bool
	// Size is the expected size of the whole file. A reader that ends sooner was
	// interrupted.
	Size int64
	// Part names the unfinished file, so that an interrupted Put can go on from
	// Offset. Without it nothing is kept.
	Part   string
	Offset int64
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
	Mkdir(ctx context.Context, path string) error
	Symlink(ctx context.Context, target, path string) error
	Rename(ctx context.Context, from, to string, replace bool) error
	// Remove deletes one file, link or empty folder.
	Remove(ctx context.Context, path string) error
	SetAttributes(ctx context.Context, path string, a Attributes) error
	Space(ctx context.Context, path string) (Space, error)
}
