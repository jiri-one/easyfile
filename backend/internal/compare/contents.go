package compare

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"path"
	"sync/atomic"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
)

type Buffers chan []byte

func NewBuffers() Buffers {
	buffers := make(Buffers, 2)
	for range cap(buffers) {
		buffers <- nil
	}
	return buffers
}

func (buffers Buffers) Checksum(ctx context.Context, place files.FS, name string, size int64, bytes *atomic.Int64) (string, error) {
	var block []byte
	select {
	case block = <-buffers:
		if block == nil {
			block = make([]byte, 1<<20)
		}
		defer func() { buffers <- block }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	var in io.ReadCloser
	var err error
	if _, disk := place.(*local.FS); disk {
		in, err = local.OpenRegular(name)
	} else {
		in, err = place.Open(ctx, name, 0)
	}
	if err != nil {
		return "", err
	}
	sum, err := hashFile(ctx, in, block, size, bytes)
	if closed := in.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return "", files.Wrap(name, err)
	}
	return sum, nil
}

func hashFile(ctx context.Context, in io.Reader, block []byte, size int64, bytes *atomic.Int64) (string, error) {
	hash := sha256.New()
	var read int64
	for ctx.Err() == nil {
		n, err := in.Read(block)
		hash.Write(block[:n])
		read += int64(n)
		if bytes != nil {
			bytes.Add(int64(n))
		}
		if err == io.EOF {
			if size >= 0 && read != size {
				return "", errors.New("file size changed during comparison")
			}
			return hex.EncodeToString(hash.Sum(nil)), nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", ctx.Err()
}

type digest struct {
	sum string
	err error
}

func (s *scan) sums(i int, rows []api.Difference) <-chan digest {
	side := &s.sides[i]
	out := make(chan digest, 16)
	s.workers.Go(func() {
		defer close(out)
		emit := func(sum string, err error) {
			if err != nil && files.CodeOf(err) == files.Offline {
				s.stop()
				return
			}
			select {
			case out <- digest{sum, err}:
			case <-s.ctx.Done():
			}
		}
		if peer, ok := side.place.(*remote.Client); ok {
			paths := make([]string, len(rows))
			for j, row := range rows {
				paths[j] = path.Join(side.root, row.Path)
			}
			err := peer.Checksums(s.ctx, paths, func(j int, sum string, err error) {
				if err == nil {
					s.bytes.Add(rows[j].Left.Size)
				}
				emit(sum, err)
			})
			if err != nil {
				s.stop()
			}
			return
		}
		for _, row := range rows {
			if s.ctx.Err() != nil {
				return
			}
			sum, err := s.buffers.Checksum(s.ctx, side.place, path.Join(side.root, row.Path), row.Left.Size, &s.bytes)
			emit(sum, err)
		}
	})
	return out
}

func (s *scan) contents(rows []api.Difference) {
	left, right := s.sums(0, rows), s.sums(1, rows)
	for _, d := range rows {
		a, b := <-left, <-right
		if s.ctx.Err() != nil {
			return
		}
		switch {
		case a.err != nil:
			s.problem(d.Path, 0, a.err)
		case b.err != nil:
			s.problem(d.Path, 1, b.err)
		case a.sum == b.sum:
			s.same.Add(1)
		default:
			s.send(d)
		}
	}
	// A broken response can end just after its last line.
	<-left
	<-right
}
