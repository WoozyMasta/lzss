// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/lzss

package lzss

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"testing"
)

// dataAndErrorReader returns its bytes and terminal error in the same Read call.
type dataAndErrorReader struct {
	data []byte
	err  error
	done bool
}

// readCountingReader records bytes returned by its underlying reader.
type readCountingReader struct {
	base  io.Reader // Source being measured.
	count int64     // Bytes returned by Read.
	calls int       // Number of Read calls.
}

// readCountWriter fails on a write call or after the source reads a threshold.
type readCountWriter struct {
	source        *readCountingReader // Reader used to observe source read-ahead.
	failAtCall    int                 // Write call that returns err, or zero.
	failAfterRead int64               // Read count that enables failure, or zero.
	calls         int                 // Number of writes attempted.
	written       int64               // Bytes accepted before failure.
	err           error               // Error returned at the configured failure point.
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

// TestCompressToWriterProcessesBytesBeforeEOF
// checks streaming compression processes data returned with EOF.
func TestCompressToWriterProcessesBytesBeforeEOF(t *testing.T) {
	input := []byte("bytes with eof")

	for _, searchLimit := range []int{0, 256} {
		want, err := Compress(input, &CompressOptions{SearchLimit: searchLimit})
		if err != nil {
			t.Fatal(err)
		}

		var output bytes.Buffer

		consumed, written, err := CompressToWriter(
			&output,
			&dataAndErrorReader{data: input, err: io.EOF},
			&CompressOptions{SearchLimit: searchLimit},
		)
		if err != nil {
			t.Fatal(err)
		}

		if consumed != int64(len(input)) || written != int64(len(want)) || !bytes.Equal(output.Bytes(), want) {
			t.Fatalf(
				"SearchLimit=%d consumed=%d written=%d wantWritten=%d outputMatches=%t",
				searchLimit, consumed, written, len(want), bytes.Equal(output.Bytes(), want),
			)
		}
	}
}

// TestCompressToWriterStopsReadingAfterEOF checks later data is not consumed after EOF.
func TestCompressToWriterStopsReadingAfterEOF(t *testing.T) {
	for _, searchLimit := range []int{0, 2048} {
		t.Run(fmt.Sprintf("search-limit-%d", searchLimit), func(t *testing.T) {
			reader := &readCountingReader{base: bytes.NewReader([]byte("abc"))}

			var output bytes.Buffer

			consumed, written, err := CompressToWriter(
				&output,
				reader,
				&CompressOptions{SearchLimit: searchLimit},
			)
			if err != nil {
				t.Fatal(err)
			}

			if consumed != 3 || written != int64(output.Len()) {
				t.Fatalf(
					"consumed=%d written=%d output-size=%d; want consumed=3",
					consumed, written, output.Len(),
				)
			}

			if reader.calls != 2 {
				t.Fatalf("Read calls=%d want=2", reader.calls)
			}

			decoded, err := Decompress(output.Bytes(), len("abc"), nil)
			if err != nil {
				t.Fatal(err)
			}

			if string(decoded) != "abc" {
				t.Fatalf("decoded=%q want=%q", decoded, "abc")
			}
		})
	}
}

// TestCompressToWriterProcessesBytesBeforeReaderError
// checks streaming compression writes data returned with a reader error.
func TestCompressToWriterProcessesBytesBeforeReaderError(t *testing.T) {
	wantErr := errors.New("read failed")

	for _, searchLimit := range []int{0, 256} {
		for _, input := range [][]byte{[]byte("bytes then error"), bytes.Repeat([]byte("x"), MaxMatch)} {
			var output bytes.Buffer

			consumed, written, err := CompressToWriter(
				&output,
				&dataAndErrorReader{data: input, err: wantErr},
				&CompressOptions{SearchLimit: searchLimit},
			)

			if !errors.Is(err, wantErr) {
				t.Fatalf("SearchLimit=%d input length=%d: error = %v, want %v", searchLimit, len(input), err, wantErr)
			}

			if consumed != int64(len(input)) || written != int64(output.Len()) || written == 0 {
				t.Fatalf(
					"SearchLimit=%d input length=%d: consumed=%d written=%d output=%d",
					searchLimit, len(input), consumed, written, output.Len(),
				)
			}
		}
	}
}

// TestCompressToWriterCountsReadAheadOnWriterErrors checks reported input counts
// include bytes already read from src when dst fails.
func TestCompressToWriterCountsReadAheadOnWriterErrors(t *testing.T) {
	input := make([]byte, 2*compressReadBufferSize)
	pattern := []byte("0123456789abcdef")

	for index := range input {
		input[index] = pattern[index&(len(pattern)-1)]
	}

	t.Run("first write and search limits", func(t *testing.T) {
		for _, searchLimit := range []int{0, 256, 2048, MaxOffset} {
			t.Run(fmt.Sprintf("search-limit-%d", searchLimit), func(t *testing.T) {
				source := &readCountingReader{base: bytes.NewReader(input)}
				writer := &readCountWriter{
					failAtCall: 1,
					err:        errors.New("write failed"),
				}

				consumed, written, err := CompressToWriter(writer, source, &CompressOptions{
					SearchLimit: searchLimit,
				})
				if !errors.Is(err, writer.err) {
					t.Fatalf("error=%v want=%v", err, writer.err)
				}

				if consumed != source.count || written != writer.written {
					t.Fatalf(
						"consumed=%d read=%d written=%d accepted=%d",
						consumed, source.count, written, writer.written,
					)
				}

				if source.count < compressReadBufferSize {
					t.Fatalf("read=%d want at least one refill", source.count)
				}
			})
		}
	})

	t.Run("write failure after refill", func(t *testing.T) {
		source := &readCountingReader{base: bytes.NewReader(input)}
		writer := &readCountWriter{
			source:        source,
			failAfterRead: compressReadBufferSize,
			err:           errors.New("write failed after refill"),
		}

		consumed, written, err := CompressToWriter(writer, source, &CompressOptions{SearchLimit: 256})
		if !errors.Is(err, writer.err) {
			t.Fatalf("error=%v want=%v", err, writer.err)
		}

		if consumed != source.count || source.count <= compressReadBufferSize {
			t.Fatalf("consumed=%d read=%d want read past first refill", consumed, source.count)
		}

		if written != writer.written || written == 0 {
			t.Fatalf("written=%d accepted=%d", written, writer.written)
		}
	})

	t.Run("checksum write failure", func(t *testing.T) {
		source := &readCountingReader{base: bytes.NewReader(input)}
		writer := &readCountWriter{
			source:     source,
			failAtCall: len(input)/FlagBits + 1,
			err:        errors.New("checksum write failed"),
		}

		consumed, written, err := CompressToWriter(writer, source, &CompressOptions{SearchLimit: 1})
		if !errors.Is(err, writer.err) {
			t.Fatalf("error=%v want=%v", err, writer.err)
		}

		if writer.calls != len(input)/FlagBits+1 {
			t.Fatalf("write calls=%d want=%d", writer.calls, len(input)/FlagBits+1)
		}

		if consumed != source.count || source.count != int64(len(input)) {
			t.Fatalf("consumed=%d read=%d want=%d", consumed, source.count, len(input))
		}

		if written != writer.written || written == 0 {
			t.Fatalf("written=%d accepted=%d", written, writer.written)
		}
	})
}

// TestCompressToWriterRejectsShortWrite
// checks streaming compression reports short destination writes.
func TestCompressToWriterRejectsShortWrite(t *testing.T) {
	input := []byte("short writer payload")
	writer := &shortWriteWriter{shortOnCall: 2}
	consumed, written, err := CompressToWriter(writer, bytes.NewReader(input), &CompressOptions{SearchLimit: 1})

	if !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("error = %v, want %v", err, io.ErrShortWrite)
	}

	if consumed != int64(len(input)) || written != int64(writer.output.Len()) || written == 0 {
		t.Fatalf("consumed=%d input=%d written=%d output=%d", consumed, len(input), written, writer.output.Len())
	}
}

// TestCompressToWriterValidatesBeforeReading checks invalid options and empty input.
func TestCompressToWriterValidatesBeforeReading(t *testing.T) {
	source := &readCountingReader{base: bytes.NewReader([]byte("input"))}
	_, _, err := CompressToWriter(io.Discard, source, &CompressOptions{MinMatchLength: 4})

	if !errors.Is(err, ErrInvalidMinMatchLength) {
		t.Fatalf("error=%v want=%v", err, ErrInvalidMinMatchLength)
	}

	if source.calls != 0 {
		t.Fatalf("invalid options caused %d source reads", source.calls)
	}

	empty := &readCountingReader{base: bytes.NewReader(nil)}
	_, _, err = CompressToWriter(io.Discard, empty, &CompressOptions{SearchLimit: 256})

	if !errors.Is(err, ErrEmptyInput) {
		t.Fatalf("error=%v want=%v", err, ErrEmptyInput)
	}

	if empty.count != 0 || empty.calls == 0 {
		t.Fatalf("empty source bytes=%d reads=%d", empty.count, empty.calls)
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

// TestDecompressToWriterTruncatedChecksumKeepsPartialOutput
// checks streaming decode may write output before it can read the checksum trailer.
func TestDecompressToWriterTruncatedChecksumKeepsPartialOutput(t *testing.T) {
	input := bytes.Repeat([]byte("stream output before checksum "), 4096)

	encoded, err := Compress(input, nil)
	if err != nil {
		t.Fatal(err)
	}

	truncated := encoded[:len(encoded)-2]

	var output bytes.Buffer

	consumed, err := DecompressToWriter(&output, bytes.NewReader(truncated), len(input), nil)

	if !errors.Is(err, ErrInputTooShort) {
		t.Fatalf("error=%v want=%v", err, ErrInputTooShort)
	}

	if consumed != int64(len(truncated)) {
		t.Fatalf("consumed=%d want=%d", consumed, len(truncated))
	}

	if output.Len() == 0 || output.Len() >= len(input) {
		t.Fatalf("output length=%d want partial output between 0 and %d", output.Len(), len(input))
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

// TestDecompressUntilEOFReturnsCompletedBlocksOnPrematureEOF
// checks the provider requests blocks independently of physical EOF and preserves earlier results.
func TestDecompressUntilEOFReturnsCompletedBlocksOnPrematureEOF(t *testing.T) {
	input := []byte("first block")

	encoded, err := Compress(input, nil)
	if err != nil {
		t.Fatal(err)
	}

	providerCalls := 0
	blocks, consumed, err := DecompressUntilEOF(bytes.NewReader(encoded), func() (int, bool) {
		providerCalls++

		return len(input), providerCalls <= 2
	}, nil)

	if !errors.Is(err, ErrUnexpectedEOF) {
		t.Fatalf("error=%v want=%v", err, ErrUnexpectedEOF)
	}

	if consumed != int64(len(encoded)) || len(blocks) != 1 || !bytes.Equal(blocks[0], input) {
		t.Fatalf("consumed=%d blocks=%d", consumed, len(blocks))
	}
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

// Read counts bytes returned by the wrapped source.
func (reader *readCountingReader) Read(p []byte) (int, error) {
	reader.calls++
	n, err := reader.base.Read(p)
	reader.count += int64(n)

	return n, err
}

// Write fails on the configured call or after the source passes a read threshold.
func (writer *readCountWriter) Write(p []byte) (int, error) {
	writer.calls++
	if writer.failAtCall > 0 && writer.calls == writer.failAtCall {
		return 0, writer.err
	}

	if writer.failAfterRead > 0 && writer.source.count > writer.failAfterRead {
		return 0, writer.err
	}

	writer.written += int64(len(p))

	return len(p), nil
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
