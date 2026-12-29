package operations

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/bzip2"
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
	"github.com/ulikunitz/xz"
)

// Archives come from strangers, so none of them may choose how much memory it needs.
const windowLimit = 64 << 20

var tarballs = map[string]func(io.Reader) (io.ReadCloser, error){
	".tar":     openTar,
	".tar.gz":  openGzip,
	".tgz":     openGzip,
	".tar.bz2": openBzip2,
	".tbz2":    openBzip2,
	".tar.xz":  openXz,
	".txz":     openXz,
	".tar.zst": openZstd,
	".tzst":    openZstd,
}

func openTar(in io.Reader) (io.ReadCloser, error)   { return io.NopCloser(in), nil }
func openGzip(in io.Reader) (io.ReadCloser, error)  { return gzip.NewReader(in) }
func openBzip2(in io.Reader) (io.ReadCloser, error) { return io.NopCloser(bzip2.NewReader(in)), nil }

func openXz(in io.Reader) (io.ReadCloser, error) {
	out, err := xz.ReaderConfig{DictCap: windowLimit}.NewReader(bufio.NewReader(in))
	return io.NopCloser(out), err
}

func openZstd(in io.Reader) (io.ReadCloser, error) {
	out, err := zstd.NewReader(in, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxWindow(windowLimit))
	if err != nil {
		return nil, err
	}
	return out.IOReadCloser(), nil
}

func tarball(name string) func(io.Reader) (io.ReadCloser, error) {
	name = strings.ToLower(name)
	for extension, open := range tarballs {
		if strings.HasSuffix(name, extension) {
			return open
		}
	}
	return nil
}

func isZip(name string) bool { return strings.HasSuffix(strings.ToLower(name), ".zip") }

type archiveSource struct {
	ctx     context.Context
	place   files.FS
	name    string
	size    int64
	control Control
	stream  io.ReadCloser
	start   int64
	window  []byte
}

type visitor func(string, files.Entry, io.Reader) error

func (a *archiveSource) close() {
	if a.stream != nil {
		a.stream.Close()
		a.stream = nil
	}
}

func (a *archiveSource) fill(offset int64) error {
	if offset != a.start+int64(len(a.window)) {
		a.close()
	}
	if a.window == nil {
		a.window = make([]byte, 0, 512<<10)
	}
	a.start = offset
	a.window = a.window[:0]
	b := a.window[:min(int64(cap(a.window)), a.size-offset)]
	err := retry(a.control, func() error {
		if f, ok := a.place.(interface {
			ReadRange(context.Context, string, []byte, int64, int64) error
		}); ok {
			return f.ReadRange(a.ctx, a.name, b, offset, a.size)
		}
		if a.stream == nil {
			r, err := a.place.Open(a.ctx, a.name, offset)
			if err != nil {
				return err
			}
			a.stream = r
		}
		_, err := io.ReadFull(a.stream, b)
		if err != nil {
			a.close()
		}
		return err
	})
	if err == nil {
		a.window = b
	}
	return err
}

func (a *archiveSource) ReadAt(buf []byte, offset int64) (int, error) {
	var n int
	for n < len(buf) {
		if offset < 0 || offset >= a.size {
			return n, io.EOF
		}
		if offset < a.start || offset >= a.start+int64(len(a.window)) {
			if err := a.fill(offset); err != nil {
				return n, err
			}
		}
		m := copy(buf[n:], a.window[offset-a.start:])
		n += m
		offset += int64(m)
	}
	return n, nil
}

func (a *archiveSource) walk(scan bool, visit visitor) error {
	if isZip(a.name) {
		defer a.close()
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
	input, err := tarball(a.name)(reader)
	if err != nil {
		return err
	}
	defer input.Close()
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
		in := openMember(file, &entry, scan)
		err = visit(name, entry, in)
		if in != nil {
			in.Close()
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func openMember(file *zip.File, entry *files.Entry, scan bool) io.ReadCloser {
	if file.Method != zip.Store && file.Method != zip.Deflate {
		entry.Kind = files.Other
		return nil
	}
	if scan && entry.Kind != files.Link || entry.Kind == files.Dir {
		return nil
	}
	in, err := file.Open()
	if err != nil {
		entry.Kind = files.Other
		return nil
	}
	if entry.Kind == files.Link {
		data, err := io.ReadAll(io.LimitReader(in, 4097))
		if err != nil || len(data) > 4096 {
			in.Close()
			entry.Kind = files.Other
			return nil
		}
		entry.Target = local.Encode(string(data))
	}
	return in
}
