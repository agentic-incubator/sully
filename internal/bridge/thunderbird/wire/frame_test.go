package wire

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestFramesRoundTrip(t *testing.T) {
	// "Native" is little-endian on every computer sully runs on today, but the format says "the
	// computer's own byte order", so both are tested.
	orders := map[string]binary.ByteOrder{"little-endian": binary.LittleEndian, "big-endian": binary.BigEndian}
	payloads := [][]byte{
		[]byte(`{"id":1,"op":"ping"}`),
		[]byte(`{}`),
		{},
		[]byte(`{"subject":"Gr` + string(rune(0xFC)) + string(rune(0xDF)) + `e"}`),
		bytes.Repeat([]byte("x"), FrameLimit),
	}
	for name, order := range orders {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			for _, p := range payloads {
				if err := writeFrame(&buf, order, p); err != nil {
					t.Fatalf("write %d bytes: %v", len(p), err)
				}
			}
			for _, want := range payloads {
				got, err := readFrame(&buf, order, false)
				if err != nil {
					t.Fatalf("read: %v", err)
				}
				if !bytes.Equal(got, want) {
					t.Fatalf("read %d bytes, want %d", len(got), len(want))
				}
			}
			if _, err := readFrame(&buf, order, false); !errors.Is(err, io.EOF) {
				t.Errorf("after the last frame: %v, want io.EOF", err)
			}
		})
	}
}

func TestFrameHeaderIsNativeOrder(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteFrame(&buf, []byte(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	if got := binary.NativeEndian.Uint32(buf.Bytes()[:4]); got != 7 {
		t.Errorf("length in the header = %d, want 7", got)
	}
	if got := buf.Bytes()[4:]; string(got) != `{"a":1}` {
		t.Errorf("payload = %q", got)
	}
	got, err := ReadFrame(&buf)
	if err != nil || string(got) != `{"a":1}` {
		t.Errorf("ReadFrame = %q, %v", got, err)
	}
}

func TestWriteFrameRefusesOversized(t *testing.T) {
	var buf bytes.Buffer
	err := WriteFrame(&buf, make([]byte, FrameLimit+1))
	var tooLarge *TooLargeError
	if !errors.As(err, &tooLarge) {
		t.Fatalf("err = %v, want a TooLargeError", err)
	}
	if buf.Len() != 0 {
		t.Errorf("%d bytes were written for a frame that was refused", buf.Len())
	}
}

func header(size uint32) []byte {
	var head [4]byte
	binary.NativeEndian.PutUint32(head[:], size)
	return head[:]
}

func TestReadFrameRefusesOversized(t *testing.T) {
	stream := append(header(FrameLimit+1), make([]byte, 16)...)
	_, err := ReadFrame(bytes.NewReader(stream))
	var tooLarge *TooLargeError
	if !errors.As(err, &tooLarge) {
		t.Fatalf("err = %v, want a TooLargeError", err)
	}
	if tooLarge.Skipped || tooLarge.Size != FrameLimit+1 {
		t.Errorf("got %+v", tooLarge)
	}
	if !strings.Contains(err.Error(), "over the limit") {
		t.Errorf("message = %q", err)
	}
}

// countingReader fails the test if more than limit bytes are ever read from it.
type countingReader struct {
	t     *testing.T
	r     io.Reader
	read  int
	limit int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.read += n
	if c.read > c.limit {
		c.t.Fatalf("read %d bytes, more than the %d allowed", c.read, c.limit)
	}
	return n, err
}

func TestReadFrameDoesNotReadAnOversizedFrame(t *testing.T) {
	// A frame that claims 4 GB must be refused from its header alone.
	stream := io.MultiReader(bytes.NewReader(header(1<<32-1)), strings.NewReader(strings.Repeat("x", 1<<20)))
	r := &countingReader{t: t, r: stream, limit: 4}
	if _, err := ReadFrame(r); err == nil {
		t.Fatal("a 4 GB frame was accepted")
	}
	if _, err := ReadFrameSkipping(&countingReader{t: t, r: bytes.NewReader(header(1<<32 - 1)), limit: 4}); err == nil {
		t.Fatal("a 4 GB frame was accepted")
	}
}

func TestReadFrameSkippingStaysInStep(t *testing.T) {
	var stream bytes.Buffer
	stream.Write(header(FrameLimit + 10))
	stream.Write(make([]byte, FrameLimit+10))
	if err := WriteFrame(&stream, []byte(`{"id":2}`)); err != nil {
		t.Fatal(err)
	}
	_, err := ReadFrameSkipping(&stream)
	var tooLarge *TooLargeError
	if !errors.As(err, &tooLarge) || !tooLarge.Skipped {
		t.Fatalf("err = %v, want a skipped TooLargeError", err)
	}
	got, err := ReadFrameSkipping(&stream)
	if err != nil || string(got) != `{"id":2}` {
		t.Errorf("the frame after the oversized one = %q, %v", got, err)
	}
}

func TestReadFrameTruncated(t *testing.T) {
	whole := append(header(10), []byte("0123456789")...)
	for cut := 1; cut < len(whole); cut++ {
		_, err := ReadFrame(bytes.NewReader(whole[:cut]))
		if !errors.Is(err, ErrTruncated) {
			t.Errorf("stream cut at %d bytes: %v, want ErrTruncated", cut, err)
		}
	}
	if _, err := ReadFrame(bytes.NewReader(nil)); !errors.Is(err, io.EOF) {
		t.Errorf("empty stream: %v, want io.EOF", err)
	}
	// An oversized frame that ends early while being skipped.
	short := append(header(FrameLimit+100), make([]byte, 50)...)
	if _, err := ReadFrameSkipping(bytes.NewReader(short)); !errors.Is(err, ErrTruncated) {
		t.Errorf("oversized and cut short: %v, want ErrTruncated", err)
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("the pipe broke") }

func TestReadFramePassesOnOtherErrors(t *testing.T) {
	if _, err := ReadFrame(failingReader{}); err == nil || errors.Is(err, io.EOF) || errors.Is(err, ErrTruncated) {
		t.Errorf("err = %v, want the reader's own error", err)
	}
}

// FuzzFrames feeds whatever bytes arrive to the frame reader. It must never panic, never hand out
// more than FrameLimit bytes, and whatever it accepts must survive being written and read again.
func FuzzFrames(f *testing.F) {
	f.Add([]byte{})
	f.Add(append(header(2), '{', '}'))
	f.Add(append(header(5), '{', '}'))
	f.Add(header(FrameLimit + 1))
	f.Add(header(1<<32 - 1))
	f.Add(append(append(header(2), '{', '}'), append(header(4), 'n', 'u', 'l', 'l')...))
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, read := range []func(io.Reader) ([]byte, error){ReadFrame, ReadFrameSkipping} {
			r := bytes.NewReader(data)
			for range 64 {
				payload, err := read(r)
				var tooLarge *TooLargeError
				if errors.As(err, &tooLarge) && tooLarge.Skipped {
					continue
				}
				if err != nil {
					break
				}
				if len(payload) > FrameLimit {
					t.Fatalf("a frame of %d bytes was accepted", len(payload))
				}
				var buf bytes.Buffer
				if err := WriteFrame(&buf, payload); err != nil {
					t.Fatalf("an accepted frame could not be written again: %v", err)
				}
				again, err := ReadFrame(&buf)
				if err != nil || !bytes.Equal(again, payload) {
					t.Fatalf("a frame changed on its way through: %v", err)
				}
			}
		}
	})
}
