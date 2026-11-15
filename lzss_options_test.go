// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/lzss

package lzss

import (
	"bytes"
	"errors"
	"io"
	"strconv"
	"testing"
)

// TestEncodeRejectsInvalidOptions checks slice and streaming encoders reject invalid options.
func TestEncodeRejectsInvalidOptions(t *testing.T) {
	input := []byte("option validation")
	tests := []struct {
		name string
		opts *CompressOptions
		want error
	}{
		{name: "min-match-one", opts: &CompressOptions{MinMatchLength: 1}, want: ErrInvalidMinMatchLength},
		{name: "min-match-four", opts: &CompressOptions{MinMatchLength: 4}, want: ErrInvalidMinMatchLength},
		{name: "min-match-negative", opts: &CompressOptions{MinMatchLength: -1}, want: ErrInvalidMinMatchLength},
		{name: "checksum", opts: &CompressOptions{Checksum: ChecksumMode(2)}, want: ErrInvalidChecksumMode},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := Compress(input, test.opts); !errors.Is(err, test.want) {
				t.Fatalf("Compress() error = %v, want %v", err, test.want)
			}

			_, _, err := CompressToWriter(io.Discard, bytes.NewReader(input), test.opts)
			if !errors.Is(err, test.want) {
				t.Fatalf("CompressToWriter() error = %v, want %v", err, test.want)
			}
		})
	}
}

// TestDecodeRejectsInvalidOptions checks all decoder APIs reject invalid options.
func TestDecodeRejectsInvalidOptions(t *testing.T) {
	input := []byte("option validation")

	encoded, err := Compress(input, nil)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		opts *Options
		want error
	}{
		{name: "min-match-one", opts: &Options{MinMatchLength: 1}, want: ErrInvalidMinMatchLength},
		{name: "min-match-four", opts: &Options{MinMatchLength: 4}, want: ErrInvalidMinMatchLength},
		{name: "min-match-negative", opts: &Options{MinMatchLength: -1}, want: ErrInvalidMinMatchLength},
		{name: "checksum", opts: &Options{Checksum: ChecksumMode(2)}, want: ErrInvalidChecksumMode},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			check := func(name string, err error) {
				t.Helper()

				if !errors.Is(err, test.want) {
					t.Errorf("%s error = %v, want %v", name, err, test.want)
				}
			}

			_, err := Decompress(encoded, len(input), test.opts)
			check("Decompress", err)

			_, _, err = DecompressBlock(encoded, len(input), test.opts)
			check("DecompressBlock", err)

			_, _, err = DecompressFromReader(bytes.NewReader(encoded), len(input), test.opts)
			check("DecompressFromReader", err)

			_, _, err = DecompressNFromReader(bytes.NewReader(encoded), []int{len(input)}, test.opts)
			check("DecompressNFromReader", err)

			_, _, err = DecompressUntilEOF(bytes.NewReader(encoded), func() (int, bool) {
				return len(input), true
			}, test.opts)
			check("DecompressUntilEOF", err)

			_, err = DecompressToWriter(io.Discard, bytes.NewReader(encoded), len(input), test.opts)
			check("DecompressToWriter", err)
		})
	}
}

// TestOptionNormalizationValidValues
// checks valid option values normalize and work across encode and decode APIs.
func TestOptionNormalizationValidValues(t *testing.T) {
	input := bytes.Repeat([]byte("abc"), 32)

	for _, minMatch := range []int{0, MinMatch2, MinMatchDefault} {
		t.Run(strconv.Itoa(minMatch), func(t *testing.T) {
			compressOpts := &CompressOptions{Checksum: ChecksumUnsigned, SearchLimit: 32, MinMatchLength: minMatch}

			encoded, err := Compress(input, compressOpts)
			if err != nil {
				t.Fatal(err)
			}

			decodeOpts := &Options{Checksum: ChecksumUnsigned, VerifyChecksum: true, MinMatchLength: minMatch}

			decoded, err := Decompress(encoded, len(input), decodeOpts)
			if err != nil {
				t.Fatal(err)
			}

			if !bytes.Equal(decoded, input) {
				t.Fatal("slice round-trip mismatch")
			}

			var streamEncoded bytes.Buffer

			if _, _, err := CompressToWriter(&streamEncoded, bytes.NewReader(input), compressOpts); err != nil {
				t.Fatal(err)
			}

			var streamDecoded bytes.Buffer

			if _, err := DecompressToWriter(
				&streamDecoded,
				bytes.NewReader(streamEncoded.Bytes()),
				len(input),
				decodeOpts,
			); err != nil {
				t.Fatal(err)
			}

			if !bytes.Equal(streamDecoded.Bytes(), input) {
				t.Fatal("stream round-trip mismatch")
			}
		})
	}
}

// TestNilAndZeroValueOptionsDiffer
// checks nil options use defaults while zero values retain Go's zero-value semantics.
func TestNilAndZeroValueOptionsDiffer(t *testing.T) {
	input := bytes.Repeat([]byte("A"), 128)

	encodedDefault, err := Compress(input, nil)
	if err != nil {
		t.Fatal(err)
	}

	encodedZero, err := Compress(input, &CompressOptions{})
	if err != nil {
		t.Fatal(err)
	}

	if len(encodedDefault) >= len(encodedZero) {
		t.Fatalf("default output=%d zero-value output=%d", len(encodedDefault), len(encodedZero))
	}

	encodedDefault[len(encodedDefault)-1] ^= 0xff
	if _, err := Decompress(encodedDefault, len(input), nil); err == nil {
		t.Fatal("nil decoder options accepted a checksum mismatch")
	}

	if _, err := Decompress(encodedDefault, len(input), &Options{}); err != nil {
		t.Fatalf("zero-value decoder options rejected a checksum mismatch: %v", err)
	}
}

// TestCompressSearchLimitNormalization checks search limits normalize without breaking round trips.
func TestCompressSearchLimitNormalization(t *testing.T) {
	input := bytes.Repeat([]byte("search limit corpus "), 300)

	for _, limit := range []int{-1, 0, 4095, 4096, 1 << 20} {
		opts := &CompressOptions{Checksum: ChecksumUnsigned, SearchLimit: limit}

		encoded, err := Compress(input, opts)
		if err != nil {
			t.Fatalf("SearchLimit=%d: Compress() error = %v", limit, err)
		}

		decoded, err := Decompress(encoded, len(input), nil)
		if err != nil || !bytes.Equal(decoded, input) {
			t.Fatalf("SearchLimit=%d: invalid round-trip, error = %v", limit, err)
		}
	}

	for _, limits := range [][]int{{-1, 0}, {MaxOffset, MaxOffset + 1, 1 << 20}} {
		var want []byte

		for _, limit := range limits {
			var encoded bytes.Buffer

			_, _, err := CompressToWriter(&encoded, bytes.NewReader(input), &CompressOptions{
				Checksum: ChecksumUnsigned, SearchLimit: limit,
			})
			if err != nil {
				t.Fatalf("SearchLimit=%d: CompressToWriter() error = %v", limit, err)
			}

			if want == nil {
				want = encoded.Bytes()

				continue
			}

			if !bytes.Equal(encoded.Bytes(), want) {
				t.Fatalf("normalized SearchLimit output differs for %v", limits)
			}
		}
	}
}
