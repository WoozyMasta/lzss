// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/lzss

package lzss

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand"
	"strconv"
	"testing"
)

// errorWriter returns a configured error for every write.
type errorWriter struct {
	err error
}

// maxChunkReader limits each read to size bytes.
type maxChunkReader struct {
	data []byte
	pos  int
	size int
}

// maxChunkByteReader limits bulk reads and implements byte reads for decoder tests.
type maxChunkByteReader struct {
	reader *maxChunkReader
}

// eofByteReader returns io.EOF together with the final bytes it provides.
type eofByteReader struct {
	data []byte
	pos  int
}

// noProgressReader returns no bytes and no error.
type noProgressReader struct{}

// TestDecodeGoldenVectors checks decoding against hand-authored token and back-reference vectors.
func TestDecodeGoldenVectors(t *testing.T) {
	tests := []struct {
		name    string
		payload []byte
		want    []byte
	}{
		{name: "partial-literal-group", payload: []byte{0x01, 'x'}, want: []byte("x")},
		{name: "non-overlap-backref", payload: []byte{0x07, 'A', 'B', 'C', 3, 0}, want: []byte("ABCABC")},
		{name: "overlap-backref", payload: []byte{0x01, 'A', 1, 15}, want: bytes.Repeat([]byte("A"), 19)},
		{name: "offset-2-overlap", payload: []byte{0x03, 'A', 'B', 2, 15}, want: bytes.Repeat([]byte("AB"), 10)},
		{name: "offset-3-overlap", payload: []byte{0x07, 'A', 'B', 'C', 3, 15}, want: bytes.Repeat([]byte("ABC"), 7)},
		{name: "offset-is-need-minus-one", payload: []byte{0x03, 'A', 'B', 2, 0}, want: []byte("ABABA")},
		{name: "offset-equals-need", payload: []byte{0x07, 'A', 'B', 'C', 3, 0}, want: []byte("ABCABC")},
		{name: "filler-before-output", payload: []byte{0x00, 4, 0}, want: bytes.Repeat([]byte{Filler}, 3)},
		{name: "filler-then-backref", payload: []byte{0x00, 1, 15}, want: bytes.Repeat([]byte{Filler}, 18)},
		{name: "offset-zero", payload: []byte{0x00, 0, 0}, want: make([]byte, 3)},
		{name: "final-match-is-capped", payload: []byte{0x01, 'A', 1, 15}, want: bytes.Repeat([]byte("A"), 5)},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			encoded := appendChecksum(test.payload, test.want)
			assertDecodePathsEqual(t, test.want, encoded, DefaultOptions())
		})
	}
}

// TestDecodeOverlappingBackrefMinMatch2
// checks overlapping back-reference decoding with a two-byte minimum match.
func TestDecodeOverlappingBackrefMinMatch2(t *testing.T) {
	want := bytes.Repeat([]byte("A"), 18)
	encoded := appendChecksum([]byte{0x01, 'A', 1, 15}, want)
	assertDecodePathsEqual(t, want, encoded, &Options{MinMatchLength: MinMatch2})
}

// TestRoundTripOptionMatrix checks round trips
// across checksum, search limit, and match-length options.
func TestRoundTripOptionMatrix(t *testing.T) {
	inputs := [][]byte{
		[]byte("single option matrix payload"),
		bytes.Repeat([]byte("ab"), 128),
		bytes.Repeat([]byte{0x00, 0x7f, 0x80, 0xff}, 128),
	}

	for _, searchLimit := range []int{0, 1, 64, 256, 2048, 4096} {
		for _, minMatch := range []int{MinMatchDefault, MinMatch2} {
			for _, checksum := range []ChecksumMode{ChecksumUnsigned, ChecksumSigned} {
				compressOpts := &CompressOptions{
					Checksum:       checksum,
					SearchLimit:    searchLimit,
					MinMatchLength: minMatch,
				}
				decompressOpts := &Options{
					Checksum:       checksum,
					VerifyChecksum: true,
					MinMatchLength: minMatch,
				}

				for _, input := range inputs {
					encoded, err := Compress(input, compressOpts)
					if err != nil {
						t.Fatal(err)
					}

					assertDecodePathsEqual(t, input, encoded, decompressOpts)
				}
			}
		}
	}
}

// TestCompressRatioRegression checks that representative compression ratios stay within expected bounds.
func TestCompressRatioRegression(t *testing.T) {
	longDistanceBlock := make([]byte, 3072)
	// #nosec G404 // fixed seed keeps test data reproducible.
	_, _ = rand.New(rand.NewSource(1)).Read(longDistanceBlock)

	tests := []struct {
		name     string
		input    []byte
		opts     *CompressOptions
		maxRatio float64
	}{
		{
			name:     "overlap",
			input:    bytes.Repeat([]byte("A"), 4096),
			opts:     DefaultCompressOptions(),
			maxRatio: 0.13,
		},
		{
			name:     "min-match-2",
			input:    bytes.Repeat([]byte("ab"), 2048),
			opts:     &CompressOptions{SearchLimit: 256, MinMatchLength: MinMatch2},
			maxRatio: 0.13,
		},
		{
			name:     "long-distance",
			input:    append(append([]byte(nil), longDistanceBlock...), longDistanceBlock...),
			opts:     &CompressOptions{SearchLimit: 4096},
			maxRatio: 0.65,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			encoded, err := Compress(test.input, test.opts)
			if err != nil {
				t.Fatal(err)
			}

			ratio := float64(len(encoded)) / float64(len(test.input))
			if ratio > test.maxRatio {
				t.Fatalf("ratio=%f max=%f", ratio, test.maxRatio)
			}
		})
	}
}

// TestCompressDeterministicOutput checks repeated compression produces identical bytes.
func TestCompressDeterministicOutput(t *testing.T) {
	input := bytes.Repeat([]byte("deterministic compressor payload"), 256)
	opts := &CompressOptions{Checksum: ChecksumSigned, SearchLimit: WindowSize, MinMatchLength: MinMatch2}

	first, err := Compress(input, opts)
	if err != nil {
		t.Fatal(err)
	}

	second, err := Compress(input, opts)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(first, second) {
		t.Fatal("compressed output differs between identical calls")
	}
}

// TestHashAdversarialCompressionRoundTrip checks adversarial hash inputs still round-trip correctly.
func TestHashAdversarialCompressionRoundTrip(t *testing.T) {
	input := newHashAdversarialCorpus(benchmarkCorpusSize)

	for _, minMatch := range []int{MinMatch2, MinMatchDefault} {
		t.Run("min-match="+strconv.Itoa(minMatch), func(t *testing.T) {
			opts := &CompressOptions{SearchLimit: 2048, MinMatchLength: minMatch}

			encoded, err := Compress(input, opts)
			if err != nil {
				t.Fatal(err)
			}

			repeated, err := Compress(input, opts)
			if err != nil {
				t.Fatal(err)
			}

			if !bytes.Equal(encoded, repeated) {
				t.Fatal("slice compression is not deterministic")
			}

			maxRatio := 0.49
			if minMatch > MinMatch2 {
				maxRatio = 0.48
			}

			if ratio := compressionRatio(encoded, input); ratio > maxRatio {
				t.Fatalf("slice ratio=%0.4f exceeds max=%0.4f", ratio, maxRatio)
			}

			assertDecodePathsEqual(t, input, encoded, &Options{
				MinMatchLength: minMatch,
				VerifyChecksum: true,
			})

			var streamed bytes.Buffer

			if _, _, err := CompressToWriter(&streamed, bytes.NewReader(input), opts); err != nil {
				t.Fatal(err)
			}

			var repeatedStream bytes.Buffer

			if _, _, err := CompressToWriter(&repeatedStream, bytes.NewReader(input), opts); err != nil {
				t.Fatal(err)
			}

			if !bytes.Equal(streamed.Bytes(), repeatedStream.Bytes()) {
				t.Fatal("stream compression is not deterministic")
			}

			if ratio := compressionRatio(streamed.Bytes(), input); ratio > maxRatio {
				t.Fatalf("stream ratio=%0.4f exceeds max=%0.4f", ratio, maxRatio)
			}

			assertDecodePathsEqual(t, input, streamed.Bytes(), &Options{
				MinMatchLength: minMatch,
				VerifyChecksum: true,
			})
		})
	}
}

// TestCompressToWriterDeterministicOutput checks streaming compression produces deterministic bytes.
func TestCompressToWriterDeterministicOutput(t *testing.T) {
	input := repeatPattern([]byte("ABC"), 4096)
	opts := DefaultCompressOptions()

	var first bytes.Buffer

	if _, _, err := CompressToWriter(&first, bytes.NewReader(input), opts); err != nil {
		t.Fatal(err)
	}

	var second bytes.Buffer

	if _, _, err := CompressToWriter(&second, bytes.NewReader(input), opts); err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(first.Bytes(), second.Bytes()) {
		t.Fatal("stream compressed output differs between identical calls")
	}
}

// TestCompressToWriterRoundTripAndDeterminism
// checks streaming output round-trips and remains deterministic.
func TestCompressToWriterRoundTripAndDeterminism(t *testing.T) {
	for _, corpus := range benchmarkCorpora {
		for _, minMatch := range []int{MinMatch2, MinMatchDefault} {
			for _, searchLimit := range []int{0, 64, 2048, WindowSize} {
				opts := &CompressOptions{
					Checksum:       ChecksumSigned,
					SearchLimit:    searchLimit,
					MinMatchLength: minMatch,
				}

				want, err := Compress(corpus.data, opts)
				if err != nil {
					t.Fatal(err)
				}

				decodeOpts := &Options{
					Checksum:       ChecksumSigned,
					VerifyChecksum: true,
					MinMatchLength: minMatch,
				}

				decoded, err := Decompress(want, len(corpus.data), decodeOpts)
				if err != nil {
					t.Fatalf("slice output failed to decode: %v", err)
				}

				if !bytes.Equal(decoded, corpus.data) {
					t.Fatal("slice output decoded to different data")
				}

				var got bytes.Buffer

				consumed, written, err := CompressToWriter(&got, bytes.NewReader(corpus.data), opts)
				if err != nil {
					t.Fatal(err)
				}

				if consumed != int64(len(corpus.data)) || written != int64(got.Len()) {
					t.Fatalf(
						"corpus=%s minMatch=%d searchLimit=%d: consumed=%d written=%d",
						corpus.name, minMatch, searchLimit, consumed, written,
					)
				}

				var repeated bytes.Buffer

				if _, _, err := CompressToWriter(&repeated, bytes.NewReader(corpus.data), opts); err != nil {
					t.Fatal(err)
				}

				if !bytes.Equal(got.Bytes(), repeated.Bytes()) {
					t.Fatalf(
						"corpus=%s minMatch=%d searchLimit=%d: stream output is not deterministic",
						corpus.name, minMatch, searchLimit,
					)
				}

				streamDecoded, err := Decompress(got.Bytes(), len(corpus.data), decodeOpts)
				if err != nil {
					t.Fatalf("stream output failed to decode: %v", err)
				}

				if !bytes.Equal(streamDecoded, corpus.data) {
					t.Fatalf(
						"corpus=%s minMatch=%d searchLimit=%d: stream output decoded to different data",
						corpus.name, minMatch, searchLimit,
					)
				}
			}
		}
	}
}

// TestCompressToWriterHandlesShortReads
// checks streaming compression handles readers that return short reads.
func TestCompressToWriterHandlesShortReads(t *testing.T) {
	input := bytes.Repeat([]byte("short read stream payload"), 256)

	var want bytes.Buffer

	_, _, err := CompressToWriter(&want, bytes.NewReader(input), nil)
	if err != nil {
		t.Fatal(err)
	}

	var got bytes.Buffer

	consumed, written, err := CompressToWriter(&got, &maxChunkReader{data: input, size: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}

	if consumed != int64(len(input)) || written != int64(want.Len()) || !bytes.Equal(got.Bytes(), want.Bytes()) {
		t.Fatalf(
			"consumed=%d written=%d wantWritten=%d equal=%t",
			consumed, written, want.Len(), bytes.Equal(got.Bytes(), want.Bytes()),
		)
	}

	decoded, err := Decompress(got.Bytes(), len(input), nil)
	if err != nil || !bytes.Equal(decoded, input) {
		t.Fatalf("short-read output failed to decode: %v", err)
	}
}

// TestCompressToWriterLiteralOnlyMatchesSliceForShortReads checks literal-only wire compatibility.
func TestCompressToWriterLiteralOnlyMatchesSliceForShortReads(t *testing.T) {
	input := bytes.Repeat([]byte{0x00, 0x7f, 0x80, 0xff, 0x55, 0xaa, 0x11, 0x22, 0x33}, 17)

	for _, checksum := range []ChecksumMode{ChecksumUnsigned, ChecksumSigned} {
		opts := &CompressOptions{Checksum: checksum, SearchLimit: 0}

		want, err := Compress(input, opts)
		if err != nil {
			t.Fatal(err)
		}

		for _, readSize := range []int{1, 3, 7, 8, 4096} {
			t.Run(fmt.Sprintf("mode=%d/read=%d", checksum, readSize), func(t *testing.T) {
				var got bytes.Buffer

				consumed, written, err := CompressToWriter(&got, &maxChunkReader{data: input, size: readSize}, opts)
				if err != nil {
					t.Fatal(err)
				}

				if consumed != int64(len(input)) || written != int64(len(want)) {
					t.Fatalf("counts=(%d,%d) want=(%d,%d)", consumed, written, len(input), len(want))
				}

				if !bytes.Equal(got.Bytes(), want) {
					t.Fatal("stream output differs from slice literal-only output")
				}
			})
		}
	}
}

// TestCompressToWriterRejectsReaderNoProgress
// checks streaming compression rejects readers that make no progress.
func TestCompressToWriterRejectsReaderNoProgress(t *testing.T) {
	_, _, err := CompressToWriter(io.Discard, noProgressReader{}, &CompressOptions{SearchLimit: 0})
	if !errors.Is(err, io.ErrNoProgress) {
		t.Fatalf("want io.ErrNoProgress, got %v", err)
	}
}

// TestCompressSearchLimitBoundary checks compression behavior at search-limit boundaries.
func TestCompressSearchLimitBoundary(t *testing.T) {
	block := make([]byte, 3072)
	_, _ = rand.New(rand.NewSource(2)).Read(block) // #nosec G404 // fixed seed keeps test data reproducible.
	input := append(append([]byte(nil), block...), block...)

	inside, err := Compress(input, &CompressOptions{SearchLimit: 4096})
	if err != nil {
		t.Fatal(err)
	}

	outside, err := Compress(input, &CompressOptions{SearchLimit: 2048})
	if err != nil {
		t.Fatal(err)
	}

	if len(inside) >= len(outside) {
		t.Fatalf(
			"larger search limit did not find long-distance matches: inside=%d outside=%d",
			len(inside), len(outside),
		)
	}
}

// TestCompressOffsetBoundary checks encoding and decoding at offset boundaries.
func TestCompressOffsetBoundary(t *testing.T) {
	prefix := make([]byte, WindowSize)
	_, _ = rand.New(rand.NewSource(3)).Read(prefix) // #nosec G404 // fixed seed keeps test data reproducible.

	compressors := []struct {
		name     string
		compress func([]byte, *CompressOptions) ([]byte, error)
	}{
		{
			name:     "slice",
			compress: Compress,
		},
		{
			name: "stream",
			compress: func(input []byte, opts *CompressOptions) ([]byte, error) {
				var encoded bytes.Buffer

				_, _, err := CompressToWriter(&encoded, bytes.NewReader(input), opts)

				return encoded.Bytes(), err
			},
		},
	}
	boundaries := []struct {
		name       string
		repeated   []byte
		wantOffset int
	}{
		{name: "4095", repeated: prefix[1 : 1+MaxMatch], wantOffset: MaxOffset},
		{name: "4096", repeated: prefix[:MaxMatch], wantOffset: -1},
	}

	for _, compressor := range compressors {
		t.Run(compressor.name, func(t *testing.T) {
			for _, boundary := range boundaries {
				t.Run(boundary.name, func(t *testing.T) {
					input := append(append([]byte(nil), prefix...), boundary.repeated...)

					encoded, err := compressor.compress(input, &CompressOptions{SearchLimit: WindowSize})
					if err != nil {
						t.Fatal(err)
					}

					decoded, err := Decompress(encoded, len(input), nil)
					if err != nil {
						t.Fatal(err)
					}

					if !bytes.Equal(decoded, input) {
						t.Fatal("round-trip output differs")
					}

					offsets := compressedOffsets(encoded, len(input))
					found := false

					for _, offset := range offsets {
						if offset == 0 {
							t.Fatalf("encoder emitted forbidden zero offset; offsets=%v", offsets)
						}

						if offset == boundary.wantOffset {
							found = true
						}
					}

					if boundary.wantOffset >= 0 && !found {
						t.Fatalf("encoder did not emit expected offset %d; offsets=%v", boundary.wantOffset, offsets)
					}
				})
			}
		})
	}
}

// TestCompressUsesOverlapBackrefs
// checks compression emits overlapping back-references when beneficial.
func TestCompressUsesOverlapBackrefs(t *testing.T) {
	input := bytes.Repeat([]byte("A"), 4096)

	encoded, err := Compress(input, DefaultCompressOptions())
	if err != nil {
		t.Fatal(err)
	}

	producedOverlap := false

	for _, offset := range compressedOffsets(encoded, len(input)) {
		if offset < MinMatchDefault {
			producedOverlap = true

			break
		}
	}

	if !producedOverlap {
		t.Fatal("compressor did not generate an overlapping back-reference")
	}

	assertDecodePathsEqual(t, input, encoded, DefaultOptions())
}

// TestMatchFinderInputLimit checks match finding respects the maximum supported input size.
func TestMatchFinderInputLimit(t *testing.T) {
	if matchFinderInputTooLarge(math.MaxInt32) {
		t.Fatal("maximum supported input rejected")
	}

	if strconv.IntSize == 64 {
		oversized := int64(math.MaxInt32) + 1
		if !matchFinderInputTooLarge(int(oversized)) {
			t.Fatal("oversized input accepted")
		}
	}
}

// TestMatchLengthHybridBoundaries checks match lengths at hybrid encoding boundaries.
func TestMatchLengthHybridBoundaries(t *testing.T) {
	const maxLen = MaxMatch

	left := bytes.Repeat([]byte{0x5a}, maxLen)

	for limit := 0; limit <= maxLen; limit++ {
		for common := 0; common <= limit; common++ {
			right := bytes.Clone(left)
			if common < limit {
				right[common] ^= 0xff
			}

			if got := matchLength(left, right, limit); got != common {
				t.Fatalf("limit=%d common=%d: matchLength=%d", limit, common, got)
			}
		}
	}
}

// TestDecompressBlockLenientModesIgnoreChecksum
// checks lenient block decoding ignores checksum mismatches.
func TestDecompressBlockLenientModesIgnoreChecksum(t *testing.T) {
	raw := bytes.Repeat([]byte{0x00, 0x7f, 0x80, 0xff}, 128)

	for _, checksum := range []ChecksumMode{ChecksumUnsigned, ChecksumSigned} {
		encoded, err := Compress(raw, &CompressOptions{Checksum: checksum, SearchLimit: 0})
		if err != nil {
			t.Fatal(err)
		}

		encoded[len(encoded)-1] ^= 0xff

		opts := &Options{Checksum: checksum, VerifyChecksum: false}

		decoded, consumed, err := DecompressBlock(encoded, len(raw), opts)
		if err != nil {
			t.Fatal(err)
		}

		if consumed != len(encoded) || !bytes.Equal(decoded, raw) {
			t.Fatalf("lenient decode mismatch: consumed=%d encoded=%d", consumed, len(encoded))
		}
	}
}

// TestDecompressIntoOffsetZeroClearsDestination
// checks offset-zero decoding clears the destination bytes.
func TestDecompressIntoOffsetZeroClearsDestination(t *testing.T) {
	encoded := []byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}

	for _, outLen := range []int{3, 2} {
		for _, verifyChecksum := range []bool{false, true} {
			t.Run(fmt.Sprintf("outLen=%d/verifyChecksum=%t", outLen, verifyChecksum), func(t *testing.T) {
				opts := &Options{VerifyChecksum: verifyChecksum}
				want := make([]byte, outLen)
				dst := bytes.Repeat([]byte{0xaa}, outLen)

				consumed, err := DecompressInto(dst, encoded, opts)
				if err != nil {
					t.Fatal(err)
				}

				if consumed != len(encoded) {
					t.Fatalf("DecompressInto consumed=%d want=%d", consumed, len(encoded))
				}

				if !bytes.Equal(dst, want) {
					t.Fatalf("DecompressInto output=%x want=%x", dst, want)
				}

				block, blockConsumed, err := DecompressBlock(encoded, outLen, opts)
				if err != nil {
					t.Fatal(err)
				}

				if blockConsumed != consumed || !bytes.Equal(block, dst) {
					t.Fatalf(
						"DecompressBlock output=%x consumed=%d; want %x consumed=%d",
						block, blockConsumed, dst, consumed,
					)
				}

				var writerOutput bytes.Buffer

				writerConsumed, err := DecompressToWriter(&writerOutput, bytes.NewReader(encoded), outLen, opts)
				if err != nil {
					t.Fatal(err)
				}

				if writerConsumed != int64(consumed) || !bytes.Equal(writerOutput.Bytes(), dst) {
					t.Fatalf(
						"DecompressToWriter output=%x consumed=%d; want %x consumed=%d",
						writerOutput.Bytes(), writerConsumed, dst, consumed,
					)
				}
			})
		}
	}
}

// TestDecompressBlockChecksumModeParity checks strict and lenient slice paths
// for both checksum modes.
func TestDecompressBlockChecksumModeParity(t *testing.T) {
	raw := bytes.Repeat([]byte{0x00, 0x7f, 0x80, 0xff}, 32)

	for _, checksum := range []ChecksumMode{ChecksumUnsigned, ChecksumSigned} {
		encoded, err := Compress(raw, &CompressOptions{Checksum: checksum, SearchLimit: 0})
		if err != nil {
			t.Fatal(err)
		}

		for _, verify := range []bool{true, false} {
			for _, corrupt := range []bool{true, false} {
				name := fmt.Sprintf("mode=%d/verify=%t/corrupt=%t", checksum, verify, corrupt)
				t.Run(name, func(t *testing.T) {
					input := append([]byte(nil), encoded...)
					if corrupt {
						input[len(input)-1] ^= 0xff
					}

					decoded, consumed, err := DecompressBlock(input, len(raw), &Options{
						Checksum:       checksum,
						VerifyChecksum: verify,
					})
					wantErr := verify && corrupt

					if (err != nil) != wantErr {
						t.Fatalf("error = %v, wantErr %t", err, wantErr)
					}

					if consumed != len(input) {
						t.Fatalf("consumed=%d want=%d", consumed, len(input))
					}

					if wantErr {
						if decoded != nil {
							t.Fatalf("decoded output on checksum error: %x", decoded)
						}

						return
					}

					if !bytes.Equal(decoded, raw) {
						t.Fatalf("decoded output differs from input")
					}
				})
			}
		}
	}
}

// TestStreamDecoderChecksumModes covers reader and writer checksum post-passes.
func TestStreamDecoderChecksumModes(t *testing.T) {
	raw := bytes.Repeat([]byte{0x00, 0x7f, 0x80, 0xff}, 16_384)

	for _, checksum := range []ChecksumMode{ChecksumUnsigned, ChecksumSigned} {
		encoded, err := Compress(raw, &CompressOptions{Checksum: checksum, SearchLimit: 0})
		if err != nil {
			t.Fatal(err)
		}

		for _, verify := range []bool{true, false} {
			for _, corrupt := range []bool{true, false} {
				name := fmt.Sprintf("mode=%d/verify=%t/corrupt=%t", checksum, verify, corrupt)
				t.Run(name, func(t *testing.T) {
					input := append([]byte(nil), encoded...)
					if corrupt {
						input[len(input)-1] ^= 0xff
					}

					opts := &Options{Checksum: checksum, VerifyChecksum: verify}

					decoded, consumed, readerErr := DecompressFromReader(bytes.NewReader(input), len(raw), opts)
					readerWantErr := verify && corrupt

					if (readerErr != nil) != readerWantErr {
						t.Fatalf("reader error = %v, wantErr %t", readerErr, readerWantErr)
					}

					if consumed != int64(len(input)) {
						t.Fatalf("reader consumed=%d want=%d", consumed, len(input))
					}

					if readerWantErr {
						if decoded != nil {
							t.Fatal("reader returned output on checksum error")
						}
					} else if !bytes.Equal(decoded, raw) {
						t.Fatal("reader output differs from input")
					}

					var out bytes.Buffer

					writerConsumed, writerErr := DecompressToWriter(&out, bytes.NewReader(input), len(raw), opts)
					writerWantErr := verify && corrupt

					if (writerErr != nil) != writerWantErr {
						t.Fatalf("writer error = %v, wantErr %t", writerErr, writerWantErr)
					}

					if writerConsumed != int64(len(input)) {
						t.Fatalf("writer consumed=%d want=%d", writerConsumed, len(input))
					}

					if !bytes.Equal(out.Bytes(), raw) {
						t.Fatal("writer output differs from input")
					}
				})
			}
		}
	}
}

// TestDecompressBlockTruncatedChecksumConsumption preserves strict and lenient
// consumed-byte semantics.
func TestDecompressBlockTruncatedChecksumConsumption(t *testing.T) {
	encoded, err := Compress([]byte("checksum trailer"), &CompressOptions{SearchLimit: 0})
	if err != nil {
		t.Fatal(err)
	}

	encoded = encoded[:len(encoded)-2]
	checksumStart := len(encoded) - 2

	for _, test := range []struct {
		name     string
		verify   bool
		consumed int
	}{
		{name: "strict", verify: true, consumed: len(encoded)},
		{name: "lenient", verify: false, consumed: checksumStart},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, consumed, err := DecompressBlock(encoded, len("checksum trailer"), &Options{
				VerifyChecksum: test.verify,
			})
			if !errors.Is(err, ErrInputTooShort) {
				t.Fatalf("error=%v want=%v", err, ErrInputTooShort)
			}

			if consumed != test.consumed {
				t.Fatalf("consumed=%d want=%d", consumed, test.consumed)
			}

			_, readerConsumed, readerErr := DecompressFromReader(
				bytes.NewReader(encoded), len("checksum trailer"), &Options{VerifyChecksum: test.verify},
			)
			if !errors.Is(readerErr, ErrInputTooShort) {
				t.Fatalf("reader error=%v want=%v", readerErr, ErrInputTooShort)
			}

			if readerConsumed != int64(len(encoded)) {
				t.Fatalf("reader consumed=%d want=%d", readerConsumed, len(encoded))
			}
		})
	}
}

// TestDecompressToWriterLenientModesIgnoreChecksum
// checks lenient writer decoding ignores checksum mismatches.
func TestDecompressToWriterLenientModesIgnoreChecksum(t *testing.T) {
	raw := bytes.Repeat([]byte{0x00, 0x7f, 0x80, 0xff}, 128)

	for _, checksum := range []ChecksumMode{ChecksumUnsigned, ChecksumSigned} {
		encoded, err := Compress(raw, &CompressOptions{Checksum: checksum, SearchLimit: 0})
		if err != nil {
			t.Fatal(err)
		}

		encoded[len(encoded)-1] ^= 0xff

		var out bytes.Buffer

		opts := &Options{Checksum: checksum, VerifyChecksum: false}

		consumed, err := DecompressToWriter(&out, bytes.NewReader(encoded), len(raw), opts)
		if err != nil {
			t.Fatal(err)
		}

		if consumed != int64(len(encoded)) || !bytes.Equal(out.Bytes(), raw) {
			t.Fatalf("lenient writer decode mismatch: consumed=%d encoded=%d", consumed, len(encoded))
		}
	}
}

// TestDecompressBlockTruncatedLiteralRun
// checks truncated literal runs return the expected decoding error.
func TestDecompressBlockTruncatedLiteralRun(t *testing.T) {
	encoded := []byte{0xff, 1, 2, 3, 4}
	_, consumed, err := DecompressBlock(encoded, 8, DefaultOptions())

	if !errors.Is(err, ErrUnexpectedEOFBit) {
		t.Fatalf("want ErrUnexpectedEOFBit, got %v", err)
	}

	if consumed != 1 {
		t.Fatalf("consumed=%d want=1", consumed)
	}

	_, readerConsumed, err := DecompressFromReader(
		bytes.NewReader(encoded), 8, DefaultOptions(),
	)
	if !errors.Is(err, ErrUnexpectedEOFBit) {
		t.Fatalf("reader error=%v want=%v", err, ErrUnexpectedEOFBit)
	}

	if readerConsumed != int64(len(encoded)) {
		t.Fatalf("reader consumed=%d want=%d", readerConsumed, len(encoded))
	}

	t.Run("partial-late-group", func(t *testing.T) {
		encoded := []byte{
			0xff, 'a', 'b', 'c', 'd', 'e', 'f', 'g', 'h',
			0xff, 'i', 'j', 'k', 'l', 'm', 'n', 'o', 'p',
			0xff, 'q', 'r', 's',
		}

		_, sliceConsumed, sliceErr := DecompressBlock(
			encoded, 24, DefaultOptions(),
		)
		if !errors.Is(sliceErr, ErrUnexpectedEOFBit) {
			t.Fatalf("slice error=%v want=%v", sliceErr, ErrUnexpectedEOFBit)
		}

		if sliceConsumed != 19 {
			t.Fatalf("slice consumed=%d want=19", sliceConsumed)
		}

		_, readerConsumed, readerErr := DecompressFromReader(
			bytes.NewReader(encoded), 24, DefaultOptions(),
		)
		if !errors.Is(readerErr, ErrUnexpectedEOFBit) {
			t.Fatalf("reader error=%v want=%v", readerErr, ErrUnexpectedEOFBit)
		}

		if readerConsumed != int64(len(encoded)) {
			t.Fatalf("reader consumed=%d want=%d", readerConsumed, len(encoded))
		}

		var output bytes.Buffer

		writerConsumed, writerErr := DecompressToWriter(
			&output, bytes.NewReader(encoded), 24, DefaultOptions(),
		)
		if !errors.Is(writerErr, ErrUnexpectedEOFBit) {
			t.Fatalf("writer error=%v want=%v", writerErr, ErrUnexpectedEOFBit)
		}

		if writerConsumed != int64(len(encoded)) {
			t.Fatalf("writer consumed=%d want=%d", writerConsumed, len(encoded))
		}
	})
}

// TestDecompressFromReaderLiteralGroups
// checks reader decoding across complete and partial literal groups.
func TestDecompressFromReaderLiteralGroups(t *testing.T) {
	raw := []byte("abcdefghijk")

	encoded, err := Compress(raw, &CompressOptions{SearchLimit: 0})
	if err != nil {
		t.Fatal(err)
	}

	want, wantConsumed, err := DecompressBlock(encoded, len(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		reader ByteReader
	}{
		{name: "bytes-reader", reader: bytes.NewReader(encoded)},
		{name: "buffered-reader", reader: bufio.NewReader(&maxChunkReader{data: encoded, size: 1})},
		{name: "short-reads", reader: &maxChunkByteReader{reader: &maxChunkReader{data: encoded, size: 1}}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, consumed, err := DecompressFromReader(test.reader, len(raw), nil)
			if err != nil {
				t.Fatal(err)
			}

			if consumed != int64(wantConsumed) {
				t.Fatalf("consumed=%d want=%d", consumed, wantConsumed)
			}

			if !bytes.Equal(got, want) {
				t.Fatalf("decoded=%q want=%q", got, want)
			}
		})
	}
}

// TestDecompressFromReaderLiteralGroupEOF
// checks reader decoding handles EOF within a literal group.
func TestDecompressFromReaderLiteralGroupEOF(t *testing.T) {
	fullGroup := append([]byte{0xff}, []byte("abcdefgh")...)
	partialGroup := append([]byte{0xff}, []byte("abc")...)

	tests := []struct {
		name     string
		data     []byte
		wantErr  error
		consumed int64
	}{
		{
			name:     "full-group-eof",
			data:     fullGroup,
			wantErr:  ErrInputTooShort,
			consumed: int64(len(fullGroup)),
		},
		{
			name:     "partial-group-eof",
			data:     partialGroup,
			wantErr:  ErrUnexpectedEOFBit,
			consumed: int64(len(partialGroup)),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, consumed, err := DecompressFromReader(&eofByteReader{data: test.data}, 8, &Options{
				VerifyChecksum: false,
			})
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("error=%v want=%v", err, test.wantErr)
			}

			if consumed != test.consumed {
				t.Fatalf("consumed=%d want=%d", consumed, test.consumed)
			}
		})
	}
}

// TestDecompressToWriterPropagatesWriterError
// checks writer decoding returns errors from the destination writer.
func TestDecompressToWriterPropagatesWriterError(t *testing.T) {
	wantErr := errors.New("write failed")
	raw := bytes.Repeat([]byte("writer failure payload"), 4096)

	encoded, err := Compress(raw, nil)
	if err != nil {
		t.Fatal(err)
	}

	consumed, err := DecompressToWriter(errorWriter{err: wantErr}, bytes.NewReader(encoded), len(raw), nil)
	if !errors.Is(err, wantErr) {
		t.Fatalf("want writer error, got %v", err)
	}

	if consumed <= 0 || consumed >= int64(len(encoded)) {
		t.Fatalf("unexpected consumed bytes after writer failure: %d", consumed)
	}
}

// TestDecompressToWriterHandlesShortReads
// checks writer decoding handles short reads from its source.
func TestDecompressToWriterHandlesShortReads(t *testing.T) {
	raw := bytes.Repeat([]byte{0x00, 0x7f, 0x80, 0xff}, 1024)

	encoded, err := Compress(raw, &CompressOptions{SearchLimit: 0})
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer

	consumed, err := DecompressToWriter(&out, bufio.NewReader(&maxChunkReader{data: encoded, size: 1}), len(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	if consumed != int64(len(encoded)) || !bytes.Equal(out.Bytes(), raw) {
		t.Fatalf("consumed=%d encoded=%d equal=%t", consumed, len(encoded), bytes.Equal(out.Bytes(), raw))
	}
}

// TestDecompressToWriterStopsAtBlockBoundary
// checks writer decoding stops after the requested block.
func TestDecompressToWriterStopsAtBlockBoundary(t *testing.T) {
	raw := bytes.Repeat([]byte("literal block boundary"), 128)

	first, err := Compress(raw, &CompressOptions{SearchLimit: 0})
	if err != nil {
		t.Fatal(err)
	}

	second := []byte("next block sentinel")
	stream := bytes.NewReader(append(append([]byte(nil), first...), second...))

	var out bytes.Buffer

	consumed, err := DecompressToWriter(&out, stream, len(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	if consumed != int64(len(first)) || !bytes.Equal(out.Bytes(), raw) {
		t.Fatalf("consumed=%d first=%d equal=%t", consumed, len(first), bytes.Equal(out.Bytes(), raw))
	}

	remaining, err := io.ReadAll(stream)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(remaining, second) {
		t.Fatalf("remaining stream differs: got=%q want=%q", remaining, second)
	}
}

// TestDecompressToWriterNonOverlapBackrefAcrossWindowWrap
// checks non-overlapping back-references across the window boundary.
func TestDecompressToWriterNonOverlapBackrefAcrossWindowWrap(t *testing.T) {
	prefix := make([]byte, WindowSize-FlagBits)
	for i := range prefix {
		prefix[i] = byte(i)
	}

	encoded, err := Compress(prefix, &CompressOptions{SearchLimit: 0})
	if err != nil {
		t.Fatal(err)
	}

	encoded = encoded[:len(encoded)-4]
	encoded = append(encoded, 0x00, 0xf8, 0xff)
	want := append(append([]byte(nil), prefix...), prefix[:MaxMatch]...)
	encoded = appendChecksum(encoded, want)

	var out bytes.Buffer

	consumed, err := DecompressToWriter(&out, bytes.NewReader(encoded), len(want), nil)
	if err != nil {
		t.Fatal(err)
	}

	if consumed != int64(len(encoded)) || !bytes.Equal(out.Bytes(), want) {
		t.Fatalf("consumed=%d encoded=%d equal=%t", consumed, len(encoded), bytes.Equal(out.Bytes(), want))
	}
}

// TestDecompressToWriterOverlapAcrossFlushBoundary
// checks overlapping back-references across output flushes.
func TestDecompressToWriterOverlapAcrossFlushBoundary(t *testing.T) {
	const flushThreshold = WindowSize + streamWriteBufferSize

	prefixLen := flushThreshold - 5
	prefix := bytes.Repeat([]byte{'A'}, prefixLen)
	payload := make([]byte, 0, prefixLen+prefixLen/FlagBits+8)

	for start := 0; start < prefixLen; {
		count := min(prefixLen-start, FlagBits)
		flag := byte((1 << count) - 1)

		if count == FlagBits {
			flag = 0xff
		}

		payload = append(payload, flag)
		payload = append(payload, prefix[start:start+count]...)
		start += count
	}

	payload = append(payload, 0x01, 0x0f)
	want := append(append([]byte(nil), prefix...), bytes.Repeat([]byte{'A'}, MaxMatch)...)
	encoded := appendChecksum(payload, want)

	var out bytes.Buffer

	consumed, err := DecompressToWriter(&out, bytes.NewReader(encoded), len(want), nil)
	if err != nil {
		t.Fatal(err)
	}

	if consumed != int64(len(encoded)) || !bytes.Equal(out.Bytes(), want) {
		t.Fatalf("consumed=%d encoded=%d equal=%t", consumed, len(encoded), bytes.Equal(out.Bytes(), want))
	}
}

// TestDecompressToWriterOverlapAcrossWindowWrap
// checks overlapping back-references across the window boundary.
func TestDecompressToWriterOverlapAcrossWindowWrap(t *testing.T) {
	want, encoded := makeWindowWrapBackrefBlock(benchmarkCorpusSize)

	var out bytes.Buffer

	consumed, err := DecompressToWriter(&out, bytes.NewReader(encoded), len(want), nil)
	if err != nil {
		t.Fatal(err)
	}

	if consumed != int64(len(encoded)) || !bytes.Equal(out.Bytes(), want) {
		t.Fatalf("consumed=%d encoded=%d equal=%t", consumed, len(encoded), bytes.Equal(out.Bytes(), want))
	}
}

// Write returns the configured error without writing data.
func (writer errorWriter) Write([]byte) (int, error) {
	return 0, writer.err
}

// Read delegates a limited-size bulk read.
func (reader *maxChunkByteReader) Read(p []byte) (int, error) {
	return reader.reader.Read(p)
}

// ReadByte reads one byte from the limited-size reader.
func (reader *maxChunkByteReader) ReadByte() (byte, error) {
	var b [1]byte

	n, err := reader.Read(b[:])

	if n == 1 {
		return b[0], nil
	}

	if err == nil {
		return 0, io.EOF
	}

	return 0, err
}

// Read returns remaining bytes and io.EOF when it reaches the end.
func (reader *eofByteReader) Read(p []byte) (int, error) {
	if reader.pos >= len(reader.data) {
		return 0, io.EOF
	}

	n := copy(p, reader.data[reader.pos:])
	reader.pos += n

	if reader.pos == len(reader.data) {
		return n, io.EOF
	}

	return n, nil
}

// ReadByte returns the next byte or io.EOF when exhausted.
func (reader *eofByteReader) ReadByte() (byte, error) {
	if reader.pos >= len(reader.data) {
		return 0, io.EOF
	}

	b := reader.data[reader.pos]
	reader.pos++

	return b, nil
}

// Read copies at most the configured chunk size.
func (reader *maxChunkReader) Read(p []byte) (int, error) {
	if reader.pos >= len(reader.data) {
		return 0, io.EOF
	}

	n := copy(p[:min(len(p), reader.size)], reader.data[reader.pos:])
	reader.pos += n

	return n, nil
}

// Read returns no progress.
func (noProgressReader) Read([]byte) (int, error) {
	return 0, nil
}

// appendChecksum appends the checksum for output to an encoded payload.
func appendChecksum(payload, output []byte) []byte {
	encoded := append([]byte(nil), payload...)
	checksum := sumUnsigned(output)

	var checksumBytes [4]byte

	binary.LittleEndian.PutUint32(
		checksumBytes[:],
		uint32(checksum), // #nosec G115 // preserve the checksum's raw 32-bit representation.
	)

	return append(encoded, checksumBytes[:]...)
}

// compressedOffsets extracts back-reference offsets from a compressed block.
func compressedOffsets(encoded []byte, outLen int) []int {
	var offsets []int

	inputPos := 0
	produced := 0

	for produced < outLen {
		flags := encoded[inputPos]
		inputPos++

		for bit := 0; bit < FlagBits && produced < outLen; bit++ {
			if (flags>>bit)&1 == 1 {
				inputPos++
				produced++

				continue
			}

			low := int(encoded[inputPos])
			hi := int(encoded[inputPos+1])
			inputPos += 2

			offsets = append(offsets, low+((hi&0xf0)<<4))
			produced += (hi & 0x0f) + MinMatchDefault
		}
	}

	return offsets
}
