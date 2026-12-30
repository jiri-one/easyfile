package compare

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"path"
	"sync"
	"sync/atomic"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
)

var readers = make(chan struct{}, 2)
var buffers = sync.Pool{New: func() any { return new([1 << 20]byte) }}

func Checksum(ctx context.Context, place files.FS, name string, bytes *atomic.Int64) (string, error) {
	select {
	case readers <- struct{}{}:
		defer func() { <-readers }()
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
	defer in.Close()
	buf := buffers.Get().(*[1 << 20]byte)
	defer buffers.Put(buf)
	hash := sha256.New()
	for ctx.Err() == nil {
		n, err := in.Read(buf[:])
		hash.Write(buf[:n])
		if bytes != nil {
			bytes.Add(int64(n))
		}
		if err == io.EOF {
			return hex.EncodeToString(hash.Sum(nil)), nil
		}
		if err != nil {
			return "", files.Wrap(name, err)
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
	go func() {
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
			sum, err := Checksum(s.ctx, side.place, path.Join(side.root, row.Path), &s.bytes)
			emit(sum, err)
		}
	}()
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
