package remote

import (
	"io"
	"net/http"
	"sync"

	"github.com/klauspost/compress/zstd"
)

// Packed is the encoding of JSON between two machines. On a slow line, base64 and repeated names would cost more time than the files.
const Packed = "zstd"

const packedWindow = 128 << 10

var packer = sync.OnceValue(func() *zstd.Encoder {
	encoder, _ := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedFastest), zstd.WithWindowSize(packedWindow),
		zstd.WithLowerEncoderMem(true), zstd.WithAllLitEntropyCompression(true))
	return encoder
})

func Pack(data []byte) []byte { return packer().EncodeAll(data, nil) }

// Unpack unpacks only what its reader asks for, so a limit on the reader also bounds the memory.
// Frames without content never reach that limit, so the packed body has one too.
func Unpack(body io.ReadCloser, limit int64) io.ReadCloser {
	body = http.MaxBytesReader(nil, body, limit)
	decoder, _ := zstd.NewReader(body, zstd.WithDecoderConcurrency(1), zstd.WithDecoderLowmem(true), zstd.WithDecoderMaxWindow(packedWindow))
	return struct {
		io.Reader
		io.Closer
	}{decoder, body}
}
