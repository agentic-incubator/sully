// Package wire is the small language sully and its Thunderbird add-on speak: how a message is
// framed, which requests exist, and the rules for where mail may go.
//
// The same framing is used on both hops:
//
//	Thunderbird add-on  <-- stdin/stdout -->  sully host  <-- unix socket -->  sully
//
// A frame is a 4-byte length in the computer's own byte order followed by that many bytes of
// UTF-8 JSON. That is Thunderbird's native-messaging format, and it accepts at most 1 MB per frame
// from the host, so sully keeps to FrameLimit in both directions.
package wire

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// FrameLimit is the largest frame sully sends or accepts, in bytes. It equals FRAME_LIMIT in the
// add-on's rules.js and leaves room under Thunderbird's own limit of 1 MB (1,048,576 bytes).
const FrameLimit = 1_000_000

// skipLimit is the largest oversized frame ReadFrameSkipping will read past. Anything bigger means
// the stream is not what sully expects, and reading on would only waste time.
const skipLimit = 64 << 20

// TooLargeError reports a frame that is over FrameLimit. When Skipped is true the frame's bytes
// were read and thrown away, so the next frame can be read; otherwise the stream is no longer usable.
type TooLargeError struct {
	Size    uint32
	Skipped bool
}

func (e *TooLargeError) Error() string {
	return fmt.Sprintf("a message of %d bytes is over the limit of %d bytes", e.Size, FrameLimit)
}

// ErrTruncated means the stream ended in the middle of a frame.
var ErrTruncated = errors.New("the connection closed in the middle of a message")

// ReadFrame reads one frame. It returns io.EOF when the stream ends cleanly between frames,
// ErrTruncated when it ends inside one, and a *TooLargeError (without reading the frame's bytes)
// when the frame is over FrameLimit.
func ReadFrame(r io.Reader) ([]byte, error) {
	return readFrame(r, binary.NativeEndian, false)
}

// ReadFrameSkipping is ReadFrame for a stream that must stay usable: a frame over FrameLimit is
// read and thrown away, and the *TooLargeError says so.
func ReadFrameSkipping(r io.Reader) ([]byte, error) {
	return readFrame(r, binary.NativeEndian, true)
}

// WriteFrame writes one frame. It refuses a payload over FrameLimit and writes nothing then.
func WriteFrame(w io.Writer, payload []byte) error {
	return writeFrame(w, binary.NativeEndian, payload)
}

func readFrame(r io.Reader, order binary.ByteOrder, skip bool) ([]byte, error) {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, io.EOF
		}
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, ErrTruncated
		}
		return nil, err
	}
	size := order.Uint32(head[:])
	if size > FrameLimit {
		tooLarge := &TooLargeError{Size: size}
		if skip && size <= skipLimit {
			if _, err := io.CopyN(io.Discard, r, int64(size)); err != nil {
				return nil, ErrTruncated
			}
			tooLarge.Skipped = true
		}
		return nil, tooLarge
	}
	payload := make([]byte, size)
	if _, err := io.ReadFull(r, payload); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, ErrTruncated
		}
		return nil, err
	}
	return payload, nil
}

func writeFrame(w io.Writer, order binary.ByteOrder, payload []byte) error {
	if len(payload) > FrameLimit {
		return &TooLargeError{Size: uint32(min(len(payload), 1<<32-1))} // #nosec G115 -- capped just here
	}
	// One Write call, so that frames from several writers never interleave on a pipe.
	frame := make([]byte, 4+len(payload))
	order.PutUint32(frame, uint32(len(payload))) // #nosec G115 -- at most FrameLimit
	copy(frame[4:], payload)
	_, err := w.Write(frame)
	return err
}
