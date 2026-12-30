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

func (s *scan) contents(rows []api.Difference) {
	var sums [2][]digest
	var wg sync.WaitGroup
	for i := range s.sides {
		side := &s.sides[i]
		sums[i] = make([]digest, len(rows))
		wg.Go(func() {
			for j, row := range rows {
				if s.ctx.Err() != nil {
					return
				}
				d := &sums[i][j]
				d.sum, d.err = Checksum(s.ctx, side.place, path.Join(side.root, row.Path), &s.bytes)
				if files.CodeOf(d.err) == files.Offline {
					s.stop()
					return
				}
			}
		})
	}
	wg.Wait()
	for j, d := range rows {
		if s.ctx.Err() != nil {
			return
		}
		a, b := sums[0][j], sums[1][j]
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
}
