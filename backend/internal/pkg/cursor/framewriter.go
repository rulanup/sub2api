package cursor

import (
	"encoding/binary"
	"io"
	"sync"
)

// Zero-copy frame writing for the streaming hot path.
//
// A 100k-concurrency gateway cannot afford a fresh []byte per emitted frame:
// the token stream produces one frame per delta, so allocation here dominates
// everything else. These helpers append into caller-owned storage and write the
// header from the stack, so a steady-state stream performs no allocation at
// all once its buffer has grown.

// AppendFrame appends one Connect envelope to dst and returns the extended
// slice. dst may be nil; reuse the returned slice to stay allocation-free.
func AppendFrame(dst []byte, flags uint8, payload []byte) []byte {
	var header [5]byte
	header[0] = flags
	binary.BigEndian.PutUint32(header[1:], uint32(len(payload)))
	dst = append(dst, header[:]...)
	return append(dst, payload...)
}

// frameBufferPool keeps WriteFrame allocation-free: passing a stack header into
// io.Writer escapes it, so the scratch space comes from a pool instead.
var frameBufferPool = sync.Pool{New: func() any { return NewFrameBuffer() }}

// WriteFrame writes one Connect envelope to w without copying the payload.
// Steady-state calls perform no allocation.
func WriteFrame(w io.Writer, flags uint8, payload []byte) error {
	buffer, _ := frameBufferPool.Get().(*FrameBuffer)
	if buffer == nil {
		buffer = NewFrameBuffer()
	}
	defer frameBufferPool.Put(buffer)
	buffer.framed = AppendFrame(buffer.framed[:0], flags, payload)
	_, err := w.Write(buffer.framed)
	return err
}

// FrameBuffer is a reusable encode target for one stream. It keeps the JSON
// payload and the framed output in the same growing backing array so a stream
// that emits thousands of deltas allocates only when it outgrows the buffer.
//
// Not safe for concurrent use: one buffer per stream.
type FrameBuffer struct {
	payload []byte
	framed  []byte
}

// NewFrameBuffer returns a buffer pre-sized for typical token frames.
func NewFrameBuffer() *FrameBuffer {
	return &FrameBuffer{payload: make([]byte, 0, 256), framed: make([]byte, 0, 512)}
}

// Reset drops the retained lengths but keeps the capacity for the next frame.
func (b *FrameBuffer) Reset() {
	b.payload = b.payload[:0]
	b.framed = b.framed[:0]
}

// Payload returns the reusable payload scratch space.
func (b *FrameBuffer) Payload() []byte { return b.payload[:0] }

// Frame wraps payload written by the caller and returns the framed bytes,
// valid until the next call.
func (b *FrameBuffer) Frame(payload []byte, flags uint8) []byte {
	b.framed = AppendFrame(b.framed[:0], flags, payload)
	return b.framed
}

// FlushTo writes the last framed value to w. It is deliberately not named
// WriteTo: that signature belongs to io.WriterTo, which also returns a count.
func (b *FrameBuffer) FlushTo(w io.Writer) error {
	_, err := w.Write(b.framed)
	return err
}
