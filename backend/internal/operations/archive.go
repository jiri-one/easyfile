package operations

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path"
	"strings"

	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/klauspost/compress/zstd"
)

type archiveSource struct {
	ctx     context.Context
	place   files.FS
	name    string
	size    int64
	control Control
}

type visitor func(string, files.Entry, io.Reader) error

func (a *archiveSource) ReadAt(buf []byte, offset int64) (int, error) {
	reader, err := a.place.Open(a.ctx, a.name, offset)
	if err != nil {
		return 0, err
	}
	defer reader.Close()
	return io.ReadFull(reader, buf)
}

func (a *archiveSource) walk(scan bool, visit visitor) error {
	if strings.HasSuffix(strings.ToLower(a.name), ".zip") {
		var source io.ReaderAt = a
		if _, ok := a.place.(*local.FS); ok {
			file, err := a.place.Open(a.ctx, a.name, 0)
			if err != nil {
				return err
			}
			defer file.Close()
			source = file.(io.ReaderAt)
		}
		return a.walkZip(source, scan, visit)
	}
	reader, err := a.place.Open(a.ctx, a.name, 0)
	if err != nil {
		return err
	}
	defer reader.Close()
	var input io.Reader
	if strings.HasSuffix(strings.ToLower(a.name), ".tar.gz") {
		decoder, err := gzip.NewReader(reader)
		if err != nil {
			return err
		}
		defer decoder.Close()
		input = decoder
	} else {
		decoder, err := zstd.NewReader(reader, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(32<<20))
		if err != nil {
			return err
		}
		defer decoder.Close()
		input = decoder
	}
	archive := tar.NewReader(input)
	for {
		if err := a.control.Check(); err != nil {
			return err
		}
		header, err := archive.Next()
		if err == io.EOF {
			_, err = io.Copy(io.Discard, input)
			return err
		}
		if err != nil && !errors.Is(err, tar.ErrInsecurePath) {
			return err
		}
		name := local.Encode(header.Name)
		entry := archiveEntry(name, header.FileInfo())
		if header.Typeflag == tar.TypeLink {
			entry.Kind = files.Other
		}
		if len(header.Linkname) > 4096 {
			return invalid(name)
		}
		entry.Target = local.Encode(header.Linkname)
		if err := visit(name, entry, archive); err != nil {
			return err
		}
	}
}

func archiveEntry(name string, info os.FileInfo) files.Entry {
	mode := info.Mode()
	entry := files.Entry{
		Name: path.Base(name), Size: info.Size(), Mode: uint32(mode.Perm()),
		Kind: files.Other, Modified: info.ModTime().UnixNano(),
	}
	switch {
	case mode.IsRegular():
		entry.Kind = files.File
	case mode.IsDir():
		entry.Kind = files.Dir
	case mode&os.ModeSymlink != 0:
		entry.Kind = files.Link
	}
	if mode&os.ModeSetuid != 0 {
		entry.Mode |= 04000
	}
	if mode&os.ModeSetgid != 0 {
		entry.Mode |= 02000
	}
	if mode&os.ModeSticky != 0 {
		entry.Mode |= 01000
	}
	return entry
}

func (a *archiveSource) walkZip(source io.ReaderAt, scan bool, visit visitor) error {
	archive, err := zip.NewReader(source, a.size)
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return err
	}
	for _, file := range archive.File {
		if err := a.control.Check(); err != nil {
			return err
		}
		name := local.Encode(file.Name)
		entry := archiveEntry(name, file.FileInfo())
		if scan && entry.Kind != files.Link || entry.Kind == files.Dir {
			if err := visit(name, entry, nil); err != nil {
				return err
			}
			continue
		}
		in, err := file.Open()
		if err != nil {
			return err
		}
		if entry.Kind == files.Link {
			data, err := io.ReadAll(io.LimitReader(in, 4097))
			if err != nil || len(data) > 4096 {
				in.Close()
				return invalid(name)
			}
			entry.Target = local.Encode(string(data))
		}
		err = visit(name, entry, in)
		in.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
