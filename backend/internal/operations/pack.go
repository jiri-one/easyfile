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
	"time"
	"unicode/utf8"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/klauspost/compress/zstd"
)

func archiveName(name string) bool {
	name = strings.ToLower(name)
	return strings.HasSuffix(name, ".zip") || strings.HasSuffix(name, ".tar.gz") ||
		strings.HasSuffix(name, ".tar.zst")
}

func pack(ctx context.Context, resolver Resolver, spec api.JobSpec, control Control) error {
	archive := *spec.Dest
	dest, err := resolver.Resolve(ctx, archive)
	if err != nil {
		return err
	}
	spec.Dest = nil
	contents, err := scan(ctx, resolver, spec, control, Options{})
	if err != nil {
		return err
	}
	if len(contents.items) == 0 {
		return invalid(archive.Path)
	}
	seen := make(map[string]bool)
	for _, file := range contents.items {
		if seen[file.relative] {
			return invalid(file.relative)
		}
		seen[file.relative] = true
		if sameFS(file.source, archive) && file.parent == nil {
			if err := safeDestination(file.place, file.source.Path, archive.Path, file.entry.Kind); err != nil {
				return err
			}
		}
	}
	source := files.Entry{Name: path.Base(archive.Path), Kind: files.File, Modified: time.Now().UnixNano()}
	target := &item{entry: source, target: archive.Path, relative: source.Name}
	var conflicts []api.Conflict
	if old, err := dest.Stat(ctx, archive.Path); err == nil {
		target.existing = &old
		conflicts = []api.Conflict{{Path: source.Name, Source: source, Dest: old.Entry}}
	} else if files.CodeOf(err) != files.NotFound {
		return err
	}
	answer, err := control.Plan(int64(len(contents.items)), contents.bytes, conflicts)
	if err != nil {
		return err
	}
	folder := archive
	folder.Path = path.Dir(archive.Path)
	output := plan{ctx: ctx, control: control, dest: dest, items: []*item{target}, spec: api.JobSpec{Dest: &folder}}
	if err := output.decide(answer); err != nil || target.skip {
		return err
	}
	if target.replace {
		if err := output.checkTarget(target); err != nil {
			return err
		}
	}
	reader, writer := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := contents.writeArchive(writer, archive.Path)
		writer.CloseWithError(err)
		done <- err
	}()
	opts := files.PutOptions{Size: -1, Replace: target.replace, Sync: perFileSync(dest, target.replace)}
	err = dest.Put(output.writeContext(target), target.target, reader, opts)
	reader.CloseWithError(err)
	writeErr := <-done
	if err != nil {
		return err
	}
	return errors.Join(writeErr, output.flush())
}

type archiveWriter struct {
	zip        *zip.Writer
	tar        *tar.Writer
	compressed io.WriteCloser
}

func newWriter(output io.Writer, name string) (*archiveWriter, error) {
	name = strings.ToLower(name)
	if strings.HasSuffix(name, ".zip") {
		return &archiveWriter{zip: zip.NewWriter(output)}, nil
	}
	var compressor io.WriteCloser
	var err error
	if strings.HasSuffix(name, ".tar.gz") {
		compressor, err = gzip.NewWriterLevel(output, gzip.BestSpeed)
	} else {
		compressor, err = zstd.NewWriter(output, zstd.WithEncoderConcurrency(1),
			zstd.WithEncoderLevel(zstd.SpeedFastest))
	}
	if err != nil {
		return nil, err
	}
	return &archiveWriter{tar: tar.NewWriter(compressor), compressed: compressor}, nil
}

func (a *archiveWriter) Close() error {
	if a.zip != nil {
		return a.zip.Close()
	}
	return errors.Join(a.tar.Close(), a.compressed.Close())
}

func (a *archiveWriter) header(file *item) (io.Writer, error) {
	name := local.Decode(file.relative)
	modified := time.Unix(0, file.entry.Modified)
	mode := os.FileMode(file.entry.Mode)
	if _, ok := file.place.(*local.FS); ok {
		info, err := os.Lstat(local.Decode(file.source.Path))
		if err != nil {
			return nil, files.Wrap(file.source.Path, err)
		}
		mode = info.Mode()
	}
	switch file.entry.Kind {
	case files.Dir:
		name += "/"
		mode |= os.ModeDir
	case files.Link:
		mode |= os.ModeSymlink
	}
	if a.zip != nil {
		header := zip.FileHeader{Name: name, Modified: modified, NonUTF8: !utf8.ValidString(name)}
		header.SetMode(mode)
		if file.entry.Kind == files.File {
			header.Method = zip.Deflate
		}
		writer, err := a.zip.CreateHeader(&header)
		if err == nil && file.entry.Kind == files.Link {
			_, err = io.WriteString(writer, local.Decode(file.entry.Target))
		}
		return writer, err
	}
	header := tar.Header{
		Name: name, ModTime: modified, Size: file.size(),
		Mode: int64(mode.Perm()), Typeflag: tar.TypeReg,
	}
	if mode&os.ModeSetuid != 0 {
		header.Mode |= 04000
	}
	if mode&os.ModeSetgid != 0 {
		header.Mode |= 02000
	}
	if mode&os.ModeSticky != 0 {
		header.Mode |= 01000
	}
	switch file.entry.Kind {
	case files.Dir:
		header.Typeflag = tar.TypeDir
	case files.Link:
		header.Typeflag = tar.TypeSymlink
		header.Linkname = local.Decode(file.entry.Target)
	}
	if !utf8.ValidString(name) || !utf8.ValidString(header.Linkname) {
		header.Format = tar.FormatGNU
	}
	return a.tar, a.tar.WriteHeader(&header)
}

func (p *plan) writeArchive(output io.Writer, name string) error {
	archive, err := newWriter(output, name)
	if err != nil {
		return err
	}
	buffer := make([]byte, 128<<10)
	for _, task := range p.items {
		if err := p.control.Check(); err != nil {
			return err
		}
		writer, err := archive.header(task)
		if err != nil {
			return err
		}
		if task.entry.Kind == files.File {
			in, err := task.place.Open(p.ctx, task.source.Path, 0)
			if err != nil {
				return err
			}
			reader := &checkedReader{
				source: in, remaining: task.size(),
				advance: func(n int64) error {
					if err := p.control.Check(); err != nil {
						return err
					}
					p.control.Advance(task.source.Path, 0, n)
					return nil
				},
				verify: func() error { return p.unchanged(task) },
			}
			_, err = io.CopyBuffer(writer, reader, buffer)
			in.Close()
			if err != nil {
				return err
			}
		}
		p.control.Advance(task.source.Path, 1, 0)
	}
	return archive.Close()
}
