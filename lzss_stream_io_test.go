// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/lzss

package lzss

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"testing"
)

// TestCompressToWriterProcessesBytesBeforeEOF
// checks streaming compression processes data returned with EOF.
func TestCompressToWriterProcessesBytesBeforeEOF(t *testing.T) {
	input := []byte("bytes with eof")

	want, err := Compress(input, &CompressOptions{SearchLimit: 0})
	if err != nil {
		t.Fatal(err)
	}

	var output bytes.Buffer

	consumed, written, err := CompressToWriter(
		&output,
		&dataAndErrorReader{data: input, err: io.EOF},
		&CompressOptions{SearchLimit: 0},
	)
	if err != nil {
		t.Fatal(err)
	}

	if consumed != int64(len(input)) || written != int64(len(want)) || !bytes.Equal(output.Bytes(), want) {
		t.Fatalf(
			"consumed=%d written=%d wantWritten=%d outputMatches=%t",
			consumed, written, len(want), bytes.Equal(output.Bytes(), want),
		)
	}
}

// TestCompressToWriterProcessesBytesBeforeReaderError
// checks streaming compression writes data returned with a reader error.
func TestCompressToWriterProcessesBytesBeforeReaderError(t *testing.T) {
	wantErr := errors.New("read failed")

	for _, input := range [][]byte{[]byte("bytes then error"), bytes.Repeat([]byte("x"), MaxMatch)} {
		var output bytes.Buffer

		consumed, written, err := CompressToWriter(
			&output,
			&dataAndErrorReader{data: input, err: wantErr},
			&CompressOptions{SearchLimit: 0},
		)

		if !errors.Is(err, wantErr) {
			t.Fatalf("input length=%d: error = %v, want %v", len(input), err, wantErr)
		}

		if consumed != int64(len(input)) || written != int64(output.Len()) || written == 0 {
			t.Fatalf("input length=%d: consumed=%d written=%d output=%d", len(input), consumed, written, output.Len())
		}
	}
}

// TestCompressToWriterRejectsShortWrite checks streaming compression reports short destination writes.
func TestCompressToWriterRejectsShortWrite(t *testing.T) {
	input := []byte("short writer payload")
	writer := &shortWriteWriter{shortOnCall: 2}
	consumed, written, err := CompressToWriter(writer, bytes.NewReader(input), &CompressOptions{SearchLimit: 0})

	if !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("error = %v, want %v", err, io.ErrShortWrite)
	}

	if consumed != int64(len(input)) || written != int64(writer.output.Len()) || written == 0 {
		t.Fatalf("consumed=%d input=%d written=%d output=%d", consumed, len(input), written, writer.output.Len())
	}
}

// TestCompressToWriterWritesTokenGroupOnce checks each encoded token group is written in one call.
func TestCompressToWriterWritesTokenGroupOnce(t *testing.T) {
	input := []byte{0, 1, 2, 3, 4, 5, 6, 7}
	opts := &CompressOptions{SearchLimit: WindowSize}

	writer := &writeCallCounter{}

	consumed, written, err := CompressToWriter(writer, bytes.NewReader(input), opts)
	if err != nil {
		t.Fatal(err)
	}

	if consumed != int64(len(input)) || written != int64(writer.output.Len()) {
		t.Fatalf("consumed=%d written=%d output=%d", consumed, written, writer.output.Len())
	}

	if writer.calls != 2 {
		t.Fatalf("Write calls=%d want=2 (token group and checksum)", writer.calls)
	}

	decoded, err := Decompress(writer.output.Bytes(), len(input), nil)
	if err != nil || !bytes.Equal(decoded, input) {
		t.Fatalf("stream output failed to decode: %v", err)
	}
}

// TestDecompressToWriterRejectsShortWrite checks streaming decompression reports short destination writes.
func TestDecompressToWriterRejectsShortWrite(t *testing.T) {
	input := []byte("decoded output from short writer")

	encoded, err := Compress(input, &CompressOptions{SearchLimit: 0})
	if err != nil {
		t.Fatal(err)
	}

	writer := &shortWriteWriter{shortOnCall: 1}
	consumed, err := DecompressToWriter(writer, bytes.NewReader(encoded), len(input), nil)

	if !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("error = %v, want %v", err, io.ErrShortWrite)
	}

	if consumed != int64(len(encoded)) || writer.output.Len() == 0 || writer.output.Len() >= len(input) {
		t.Fatalf("consumed=%d encoded=%d output=%d input=%d", consumed, len(encoded), writer.output.Len(), len(input))
	}
}

// TestDecompressToWriterRejectsReaderNoProgress
// checks streaming decompression rejects a reader that makes no progress.
func TestDecompressToWriterRejectsReaderNoProgress(t *testing.T) {
	_, err := DecompressToWriter(io.Discard, bufio.NewReader(noProgressReader{}), 1, nil)
	if !errors.Is(err, io.ErrNoProgress) {
		t.Fatalf("error = %v, want %v", err, io.ErrNoProgress)
	}
}

// TestDecompressToWriterSectionReader checks streaming decompression works with a section reader.
func TestDecompressToWriterSectionReader(t *testing.T) {
	want := bytes.Repeat([]byte("section reader payload "), 64)

	encoded, err := Compress(want, nil)
	if err != nil {
		t.Fatal(err)
	}

	source := bufio.NewReader(io.NewSectionReader(bytes.NewReader(encoded), 0, int64(len(encoded))))

	var output bytes.Buffer

	consumed, err := DecompressToWriter(&output, source, len(want), nil)
	if err != nil {
		t.Fatal(err)
	}

	if consumed != int64(len(encoded)) || !bytes.Equal(output.Bytes(), want) {
		t.Fatalf("consumed=%d encoded=%d outputMatches=%t", consumed, len(encoded), bytes.Equal(output.Bytes(), want))
	}
}

// TestDecompressToWriterPropagatesReaderErrorAfterBufferedBytes
// checks buffered output is handled before a reader error is returned.
func TestDecompressToWriterPropagatesReaderErrorAfterBufferedBytes(t *testing.T) {
	wantErr := errors.New("read failed")
	input := []byte("payload before a reader error")

	encoded, err := Compress(input, nil)
	if err != nil {
		t.Fatal(err)
	}

	truncated := encoded[:len(encoded)-1]
	source := bufio.NewReader(&dataAndErrorReader{data: truncated, err: wantErr})

	consumed, err := DecompressToWriter(io.Discard, source, len(input), nil)
	if !errors.Is(err, wantErr) {
		t.Fatalf("error = %v, want %v", err, wantErr)
	}

	if consumed != int64(len(truncated)) {
		t.Fatalf("consumed=%d want=%d", consumed, len(truncated))
	}
}

// TestReaderDecodeAPIsKeepFollowingBlockBuffered
// checks reader decode APIs preserve bytes after the requested blocks.
func TestReaderDecodeAPIsKeepFollowingBlockBuffered(t *testing.T) {
	first := []byte("first buffered block")
	second := []byte("second buffered block")
	sentinel := []byte("sentinel after both blocks")

	encodedFirst, err := Compress(first, nil)
	if err != nil {
		t.Fatal(err)
	}

	encodedSecond, err := Compress(second, nil)
	if err != nil {
		t.Fatal(err)
	}

	stream := bytes.Join([][]byte{encodedFirst, encodedSecond, sentinel}, nil)

	tests := []struct {
		name        string
		decodeFirst func(*bufio.Reader) error
	}{
		{
			name: "single block",
			decodeFirst: func(reader *bufio.Reader) error {
				got, consumed, decodeErr := DecompressFromReader(reader, len(first), nil)
				if decodeErr != nil {
					return decodeErr
				}

				if consumed != int64(len(encodedFirst)) || !bytes.Equal(got, first) {
					return errors.New("single-block decode mismatch")
				}

				return nil
			},
		},
		{
			name: "N blocks",
			decodeFirst: func(reader *bufio.Reader) error {
				blocks, consumed, decodeErr := DecompressNFromReader(reader, []int{len(first)}, nil)
				if decodeErr != nil {
					return decodeErr
				}

				if consumed != int64(len(encodedFirst)) || len(blocks) != 1 || !bytes.Equal(blocks[0], first) {
					return errors.New("N-block decode mismatch")
				}

				return nil
			},
		},
		{
			name: "until callback stops",
			decodeFirst: func(reader *bufio.Reader) error {
				called := false

				blocks, consumed, decodeErr := DecompressUntilEOF(reader, func() (int, bool) {
					if called {
						return 0, false
					}

					called = true

					return len(first), true
				}, nil)
				if decodeErr != nil {
					return decodeErr
				}

				if consumed != int64(len(encodedFirst)) || len(blocks) != 1 || !bytes.Equal(blocks[0], first) {
					return errors.New("until-EOF decode mismatch")
				}

				return nil
			},
		},
		{
			name: "writer",
			decodeFirst: func(reader *bufio.Reader) error {
				var output bytes.Buffer

				consumed, decodeErr := DecompressToWriter(&output, reader, len(first), nil)
				if decodeErr != nil {
					return decodeErr
				}

				if consumed != int64(len(encodedFirst)) || !bytes.Equal(output.Bytes(), first) {
					return errors.New("writer decode mismatch")
				}

				return nil
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			reader := bufio.NewReader(bytes.NewReader(stream))
			if err := test.decodeFirst(reader); err != nil {
				t.Fatal(err)
			}

			got, consumed, err := DecompressFromReader(reader, len(second), nil)
			if err != nil {
				t.Fatal(err)
			}

			if consumed != int64(len(encodedSecond)) || !bytes.Equal(got, second) {
				t.Fatalf(
					"second block consumed=%d want=%d output matches=%t",
					consumed, len(encodedSecond), bytes.Equal(got, second),
				)
			}

			remaining, err := io.ReadAll(reader)
			if err != nil {
				t.Fatal(err)
			}

			if !bytes.Equal(remaining, sentinel) {
				t.Fatalf("remaining=%q want=%q", remaining, sentinel)
			}
		})
	}
}

// dataAndErrorReader returns its bytes and terminal error in the same Read call.
type dataAndErrorReader struct {
	data []byte
	err  error
	done bool
}

// Read returns the configured data and error once.
func (reader *dataAndErrorReader) Read(p []byte) (int, error) {
	if reader.done {
		return 0, reader.err
	}

	reader.done = true
	n := copy(p, reader.data)

	return n, reader.err
}

// shortWriteWriter stores bytes and returns a short nil-error write on one call.
type shortWriteWriter struct {
	output      bytes.Buffer
	calls       int
	shortOnCall int
}

// writeCallCounter records output bytes and writer call count.
type writeCallCounter struct {
	output bytes.Buffer
	calls  int
}

// Write counts calls and appends the complete write to its buffer.
func (writer *writeCallCounter) Write(p []byte) (int, error) {
	writer.calls++

	return writer.output.Write(p)
}

// Write returns a short write on the configured call.
func (writer *shortWriteWriter) Write(p []byte) (int, error) {
	writer.calls++
	if writer.calls == writer.shortOnCall {
		n := len(p) / 2
		_, _ = writer.output.Write(p[:n])

		return n, nil
	}

	return writer.output.Write(p)
}
