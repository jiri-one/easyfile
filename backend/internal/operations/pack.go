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

func canPack(name string) bool {
	name = strings.ToLower(name)
	return isZip(name) || strings.HasSuffix(name, ".tar.gz") || strings.HasSuffix(name, ".tar.zst")
}

func pack(ctx context.Context, resolver Resolver, spec api.JobSpec, control Control, options Options) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	archive := *spec.Dest
	spec.Dest = nil
	var contents *plan
	if err := retry(control, func() error {
		var err error
		contents, err = scan(ctx, resolver, spec, control, Options{Folders: options.Folders})
		return err
	}); err != nil {
		return err
	}
	for _, file := range contents.items {
		if file.parent == nil && sameFS(file.source(), archive) {
			if err := safeDestination(file.place(), file.source().Path, archive.Path, file.entry.Kind); err != nil {
				return err
			}
		}
	}
	source := files.Entry{Name: path.Base(archive.Path), Kind: files.File, Modified: time.Now().UnixNano()}
	target := &item{entry: source, paths: &paths{target: archive.Path, relative: source.Name, source: archive}}
	folder := archive
	folder.Path = path.Dir(archive.Path)
	spec.Dest = &folder
	output := plan{ctx: ctx, control: control, items: []*item{target}, spec: spec, options: options}
	output.conflicts.Folders = contents.conflicts.Folders
	output.options.Resume = false
	err := retry(control, func() error {
		dest, err := resolver.Resolve(ctx, archive)
		if err != nil {
			return err
		}
		output.dest = dest
		dir, err := dest.Stat(ctx, folder.Path)
		if err := output.destination(folder.Path, dir, err); err != nil {
			return err
		}
		return output.inspectTarget(target, nil)
	})
	if err != nil {
		return err
	}
	own := target.existing != nil && options.ArchiveTag != "" && matchesApproval(*target.existing, options.ArchiveTag)
	if own {
		output.conflicts.Sample = nil
	} else if options.Resume && target.existing != nil {
		approved, ok := options.Approved[target.relative()]
		if !ok || !matchesApproval(*target.existing, approved.Identity) {
			output.problem(target, &files.Error{Code: files.Exists, Path: target.target()}, false)
			return nil
		}
	}
	answer, err := control.Plan(int64(len(contents.items)), contents.bytes, output.conflicts)
	if err != nil {
		return err
	}
	if own {
		answer = api.Answer{Conflicts: api.Overwrite}
	}
	if err := output.decide(answer); err != nil || target.skip {
		return err
	}
	defer output.closeDisks()
	if err := output.openDisks(); err != nil {
		return err
	}
	stop := output.watch(cancel)
	defer stop()
	err = retry(control, func() error {
		for {
			if err := control.Check(); err != nil {
				return err
			}
			err := output.sendArchive(contents, target)
			if !errors.Is(err, repack) {
				return err
			}
		}
	})
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	if err != nil {
		return err
	}
	output.recordWrite(target, nil)
	return output.finishWrites(stop)
}

var repack = errors.New("omit incomplete member")

func (p *plan) sendArchive(contents *plan, target *item) error {
	if err := p.checkTarget(target); err != nil {
		return err
	}
	reader, writer := io.Pipe()
	done := make(chan error, 1)
	var remaining []*item
	go func() {
		var err error
		remaining, err = contents.writeArchive(writer, target.target())
		if err == nil {
			p.flushing(true)
		}
		writer.CloseWithError(err)
		done <- err
	}()
	var tag string
	// After a power cut only a whole archive may have the final name, because its tag can be missing in the record.
	opts := files.PutOptions{Size: -1, Replace: target.replace, Stage: p.stage(target.target()), Sync: true, StoredETag: &tag}
	err := p.dest.Put(p.writeContext(target), target.target(), reader, opts)
	reader.CloseWithError(err)
	writeErr := <-done
	p.flushing(false)
	if errors.Is(writeErr, repack) {
		return contents.checkReads(remaining)
	}
	if err != nil {
		return err
	}
	if writeErr != nil {
		return writeErr
	}
	if tag == "" {
		if err := retry(p.control, func() error {
			info, err := p.dest.Stat(p.ctx, target.target())
			if err == nil {
				tag = info.Identity()
			}
			return err
		}); err != nil {
			return err
		}
	}
	return p.control.RememberArchive(tag)
}

type archiveWriter struct {
	zip        *zip.Writer
	tar        *tar.Writer
	compressed io.WriteCloser
}

func newWriter(output io.Writer, name string) (*archiveWriter, error) {
	name = strings.ToLower(name)
	if isZip(name) {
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
	if a == nil {
		return io.Discard, nil
	}
	name := local.Decode(file.relative())
	modified := time.Unix(0, file.entry.Modified)
	mode := os.FileMode(file.entry.Mode)
	if _, ok := file.place().(*local.FS); ok {
		info, err := os.Lstat(local.Decode(file.source().Path))
		if err != nil {
			return nil, files.Wrap(file.source().Path, err)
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

func (p *plan) writeArchive(output io.Writer, name string) (remaining []*item, err error) {
	archive, err := newWriter(output, name)
	if err != nil {
		return nil, err
	}
	buffer := make([]byte, 128<<10)
	var count, size int64
	defer func() {
		if closeErr := archive.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			p.control.Count("", -count, -size)
		}
	}()
	for i, task := range p.items {
		if err := p.control.Check(); err != nil {
			return nil, err
		}
		if !task.skip {
			var sent int64
			sent, err = p.packMember(archive, task, buffer)
			size += sent
			if err != nil {
				return p.items[i+1:], err
			}
		}
		if task.skip {
			size += task.size()
			p.control.Count(task.entry.Name, 0, task.size())
		}
		p.control.Count(task.entry.Name, 1, 0)
		count++
	}
	return nil, nil
}

// Find other unreadable files before streaming the archive again.
func (p *plan) checkReads(remaining []*item) error {
	buffer := make([]byte, 128<<10)
	var size int64
	defer func() { p.control.Count("", 0, -size) }()
	for _, task := range remaining {
		if task.skip || task.entry.Kind != files.File {
			continue
		}
		if err := p.control.Check(); err != nil {
			return err
		}
		sent, err := p.packMember(nil, task, buffer)
		size += sent
		if err != nil && !errors.Is(err, repack) {
			return err
		}
	}
	return repack
}

func (p *plan) packMember(archive *archiveWriter, task *item, buffer []byte) (int64, error) {
	var in io.ReadCloser
	if task.entry.Kind == files.File {
		var err error
		in, err = task.place().Open(p.ctx, task.source().Path, 0)
		if err != nil {
			if files.CodeOf(err) == files.Offline || p.ctx.Err() != nil {
				return 0, err
			}
			p.problem(task, err, false)
			task.skip = true
			return 0, nil
		}
		defer in.Close()
	}
	writer, err := archive.header(task)
	if e, ok := errors.AsType[*files.Error](err); ok && e.Path == task.source().Path && e.Code != files.Offline {
		task.skip = true
		p.problem(task, err, false)
		return 0, nil
	}
	if err != nil || in == nil {
		return 0, err
	}
	var sent int64
	for sent < task.size() {
		if err := p.control.Check(); err != nil {
			return sent, err
		}
		block := buffer[:min(int64(len(buffer)), task.size()-sent)]
		if _, err = io.ReadFull(in, block); err != nil {
			break
		}
		if _, err := writer.Write(block); err != nil {
			return sent, err
		}
		sent += int64(len(block))
		p.control.Advance(task.entry.Name, int64(len(block)))
	}
	if err == nil {
		err = p.unchanged(task)
	}
	if err == nil || p.ctx.Err() != nil || files.CodeOf(err) == files.Offline {
		return sent, err
	}
	// A streamed header cannot be taken back, so rebuild without this member.
	task.skip = true
	p.problem(task, files.Wrap(task.source().Path, err), false)
	return sent, repack
}
