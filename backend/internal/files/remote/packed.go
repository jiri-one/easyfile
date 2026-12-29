package remote

import (
	"io"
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
func Unpack(body io.ReadCloser) io.ReadCloser {
	decoder, _ := zstd.NewReader(body, zstd.WithDecoderConcurrency(1), zstd.WithDecoderLowmem(true), zstd.WithDecoderMaxWindow(packedWindow))
	return struct {
		io.Reader
		io.Closer
	}{decoder, body}
}
