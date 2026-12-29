package operations

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
)

var ErrStopping = errors.New("backend stopping")

func (p *plan) copyLink(task *item) error {
	if err := p.unchanged(task); err != nil {
		return err
	}
	return p.writeLink(task, task.target())
}

func WriteLink(ctx context.Context, dest files.FS, target, name string, replace bool, stage string) error {
	if !replace {
		return dest.Symlink(ctx, target, name)
	}
	if client, ok := dest.(*remote.Client); ok {
		body := map[string]string{"path": name, "target": target, "replace": files.Replacement(ctx, true), "stage": stage}
		return client.JSON(ctx, "POST", "symlink", nil, body, nil)
	}
	tmp, err := remote.UploadName(name, files.PutOptions{Stage: stage})
	if err != nil {
		return err
	}
	if err := dest.Symlink(ctx, target, tmp); err != nil {
		if stage == "" || files.CodeOf(err) != files.Exists {
			return err
		}
		previous, err := dest.Stat(ctx, tmp)
		if err != nil {
			return err
		}
		if previous.Entry.Kind != files.Link || previous.Entry.Target != target {
			return &files.Error{Code: files.Exists, Path: name}
		}
	}
	if err := dest.Rename(ctx, tmp, name, true); err != nil {
		dest.Remove(context.WithoutCancel(ctx), tmp)
		return err
	}
	return nil
}

func (p *plan) writeLink(task *item, name string) error {
	var stage string
	if task.replace {
		stage = p.stage(task.target())
	}
	if err := WriteLink(p.writeContext(task), p.dest, task.entry.Target, name, task.replace, stage); err != nil {
		return err
	}
	if _, ok := p.dest.(*local.FS); ok {
		attrs := files.Attributes{Modified: &task.entry.Modified}
		if err := local.MetadataError(p.dest.SetAttributes(p.ctx, name, attrs)); err != nil {
			return err
		}
	}
	return nil
}

func jobMark(id string) string {
	hash := sha256.Sum256([]byte(id))
	return hex.EncodeToString(hash[:8])
}

func (p *plan) partPrefix(task *item) string {
	source := task.source()
	id := orLocal(source.FS)
	if id == api.PeerFS {
		id = p.spec.Peer.Key
	}
	sum := sha256.Sum256([]byte(id + "\x00" + source.Path + "\x00" + task.relative()))
	return jobMark(p.options.JobID) + hex.EncodeToString(sum[:4])
}

func (p *plan) partID(task *item) string {
	version := sha256.Sum256([]byte(restartIdentity(task.versions.source)))
	return p.partPrefix(task) + hex.EncodeToString(version[:4])
}

func (p *plan) stage(target string) string {
	return Stage(p.options.JobID, target)
}

func Stage(id, target string) string {
	if id == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(id + "\x00" + target))
	return jobMark(id) + hex.EncodeToString(sum[:8])
}

func perFileSync(dest files.FS, required bool) bool {
	_, batch := dest.(files.Syncer)
	return required && !batch
}

func (p *plan) partial(task *item, part string) (int64, error) {
	offset, err := p.dest.Partial(p.ctx, task.target(), part)
	if err != nil {
		return 0, err
	}
	if offset < 0 || offset > task.size() {
		return 0, invalid(task.target())
	}
	return offset, nil
}

func (p *plan) dropPart(task *item) {
	if task.versions == nil || task.versions.source == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(p.ctx), 2*time.Second)
	defer cancel()
	p.dest.DropPartial(ctx, task.target(), p.partID(task))
}

func (p *plan) putOptions(task *item) files.PutOptions {
	options := files.PutOptions{
		Size: task.entry.Size, Replace: task.replace,
		Sync:       p.syncEach || perFileSync(p.dest, task.replace || p.spec.Kind == api.Move),
		Attributes: files.Attributes{Mode: &task.entry.Mode, Modified: &task.entry.Modified},
	}
	if p.spec.Kind == api.Move || task.parent == nil || task.parent.existing != nil {
		options.StoredETag = &task.stamps().output
	}
	if options.Size < 1<<20 {
		options.Stage = p.stage(task.target())
	}
	return options
}

func (p *plan) copyFile(task *item) (err error) {
	if p.lowSpace && task.repair && task.existing.Entry.Size > 0 {
		if err := p.reclaim(task); err != nil {
			return err
		}
	}
	options := p.putOptions(task)
	disk, localDest := p.dest.(*local.FS)
	_, localSource := task.place().(*local.FS)
	var inflight *transfer
	if options.Size >= 1<<20 {
		if p.spec.Kind != api.Move {
			if err := p.unchanged(task); err != nil {
				return err
			}
		}
		options.Part = p.partID(task)
		if options.Offset, err = p.startPart(task, options.Part); err != nil {
			return err
		}
		inflight, err = p.track(task, options.Part, options.Offset)
		if inflight != nil {
			defer func() { p.untrack(options.Part, err == nil) }()
		}
		if err != nil {
			return err
		}
	}
	sent := options.Offset
	if sent != 0 {
		p.control.Advance(task.entry.Name, 0, sent)
	}
	advance := func(n int64) error {
		if err := p.control.Check(); err != nil {
			return err
		}
		if err := p.ctx.Err(); err != nil {
			return err
		}
		p.control.Advance(task.entry.Name, 0, n)
		sent += n
		if inflight != nil {
			inflight.written.Store(sent)
		}
		if localSource && localDest && options.Offset > 0 && sent == options.Size {
			return p.unchanged(task)
		}
		return nil
	}
	if localDest && localSource {
		err = disk.Copy(p.writeContext(task), task.source().Path, task.target(), task.entry, options, advance)
	} else {
		err = p.stream(task, options, advance)
	}
	if err != nil {
		p.control.Advance(task.entry.Name, 0, -sent)
	}
	return err
}

func (p *plan) stream(task *item, options files.PutOptions, advance func(int64) error) error {
	var in io.ReadCloser
	var err error
	reader := &checkedReader{name: task.source().Path, remaining: options.Size - options.Offset, advance: advance}
	if src, ok := task.place().(*remote.Client); ok && options.Offset == 0 && options.Size <= remote.SnapshotLimit {
		in, err = src.OpenSnapshot(p.ctx, task.source().Path, task.entry)
	} else {
		if options.Part == "" && p.spec.Kind != api.Move {
			if err := p.unchanged(task); err != nil {
				return err
			}
		}
		in, err = task.place().Open(p.ctx, task.source().Path, options.Offset)
		reader.verify = func() error { return p.unchanged(task) }
	}
	if err != nil {
		return err
	}
	defer in.Close()
	reader.source = in
	_, fromDisk := task.place().(*local.FS)
	_, toDisk := p.dest.(*local.FS)
	if !fromDisk && !toDisk {
		// An upload asks for small pieces, and a server needs a round trip for each.
		reader.source = bufio.NewReaderSize(in, int(min(1<<20, reader.remaining)))
	}
	return p.dest.Put(p.writeContext(task), task.target(), reader, options)
}

type checkedReader struct {
	name      string
	source    io.Reader
	remaining int64
	advance   func(int64) error
	verify    func() error
}

func (r *checkedReader) Read(buf []byte) (int, error) {
	if r.remaining == 0 {
		return 0, io.EOF
	}
	n, err := r.source.Read(buf)
	r.remaining -= int64(n)
	if r.remaining < 0 {
		return 0, files.Wrap(r.name, io.ErrUnexpectedEOF)
	}
	if r.remaining == 0 && r.verify != nil {
		if e := r.verify(); e != nil {
			return 0, e
		}
	} else if r.remaining > 0 && err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	if e := r.advance(int64(n)); e != nil {
		return 0, e
	}
	if err != nil && err != io.EOF {
		err = files.Wrap(r.name, err)
	}
	return n, err
}
