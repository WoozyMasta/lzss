// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/lzss

package lzss

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

// FuzzRoundTripAllPaths fuzzes round trips through slice and streaming encode and decode APIs.
func FuzzRoundTripAllPaths(f *testing.F) {
	for _, seed := range [][]byte{
		[]byte("a"),
		bytes.Repeat([]byte("a"), 128),
		bytes.Repeat([]byte("ab"), 128),
		{0x02, 's', 'e', 'e', 'd'},
		{0x03, 's', 'e', 'e', 'd'},
		[]byte("literal-heavy seed with no intentional repetition"),
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, input []byte) {
		if len(input) == 0 || len(input) > 8*1024 {
			t.Skip()
		}

		checksum := ChecksumUnsigned
		if input[0]&1 != 0 {
			checksum = ChecksumSigned
		}

		searchLimit := 256
		if input[0]&2 != 0 {
			searchLimit = 0
		}

		for _, minMatch := range []int{MinMatchDefault, MinMatch2} {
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

			encoded, err := Compress(input, compressOpts)
			if err != nil {
				t.Fatal(err)
			}

			assertDecodePathsEqual(t, input, encoded, decompressOpts)

			var streamEncoded bytes.Buffer

			read, written, err := CompressToWriter(
				&streamEncoded, bytes.NewReader(input), compressOpts,
			)
			if err != nil || read != int64(len(input)) || written != int64(streamEncoded.Len()) {
				t.Fatalf("stream encode: read=%d written=%d error=%v", read, written, err)
			}

			assertDecodePathsEqual(t, input, streamEncoded.Bytes(), decompressOpts)
		}
	})
}

// FuzzDecodePathParity fuzzes parity between slice, reader, and writer decoding APIs.
func FuzzDecodePathParity(f *testing.F) {
	f.Add([]byte{1, 'x', 'x', 0, 0, 0}, 1, false, true)
	f.Add([]byte{0, 1, 15, 0x13, 0x04, 0, 0}, 18, true, true)
	f.Add([]byte{0xff}, 8, false, false)

	f.Fuzz(func(t *testing.T, encoded []byte, outLen int, signed, verify bool) {
		if outLen < 0 || outLen > 8*1024 || len(encoded) > 16*1024 {
			t.Skip()
		}

		mode := ChecksumUnsigned
		if signed {
			mode = ChecksumSigned
		}

		for _, minMatch := range []int{MinMatchDefault, MinMatch2} {
			opts := &Options{
				Checksum:       mode,
				VerifyChecksum: verify,
				MinMatchLength: minMatch,
			}

			sliceOut, sliceConsumed, sliceErr := DecompressBlock(encoded, outLen, opts)
			dst := bytes.Repeat([]byte{0xa5}, outLen)
			intoConsumed, intoErr := DecompressInto(dst, encoded, opts)

			if !sameDecodeErrorKind(sliceErr, intoErr) || sliceConsumed != intoConsumed {
				t.Fatalf("slice/into differ: slice=(%d,%v) into=(%d,%v)",
					sliceConsumed, sliceErr, intoConsumed, intoErr,
				)
			}

			readerOut, readerConsumed, readerErr := DecompressFromReader(
				bytes.NewReader(encoded), outLen, opts,
			)

			var writerOut bytes.Buffer

			writerConsumed, writerErr := DecompressToWriter(
				&writerOut, bytes.NewReader(encoded), outLen, opts,
			)

			if !sameDecodeErrorKind(readerErr, writerErr) {
				t.Fatalf("reader/writer errors differ: reader=%v writer=%v", readerErr, writerErr)
			}

			if !sameDecodeErrorKind(sliceErr, readerErr) &&
				!allowsValidationPrecedenceDifference(sliceErr, encoded) {
				t.Fatalf("decode errors differ: slice=%v reader=%v writer=%v",
					sliceErr, readerErr, writerErr,
				)
			}

			if sliceErr == nil {
				if sliceConsumed != int(readerConsumed) || sliceConsumed != int(writerConsumed) ||
					!bytes.Equal(sliceOut, readerOut) || !bytes.Equal(sliceOut, writerOut.Bytes()) {
					t.Fatalf("successful decode differs: slice=%d reader=%d writer=%d",
						sliceConsumed, readerConsumed, writerConsumed,
					)
				}

				if !bytes.Equal(sliceOut, dst) {
					t.Fatal("DecompressInto did not overwrite the complete destination")
				}

				continue
			}

			if sliceConsumed < 0 || sliceConsumed > len(encoded) ||
				intoConsumed < 0 || intoConsumed > len(encoded) ||
				readerConsumed < 0 || readerConsumed > int64(len(encoded)) ||
				writerConsumed < 0 || writerConsumed > int64(len(encoded)) {
				t.Fatalf("error counters outside input: slice=%d into=%d reader=%d writer=%d input=%d",
					sliceConsumed, intoConsumed, readerConsumed, writerConsumed, len(encoded),
				)
			}
		}
	})
}

// sameDecodeErrorKind compares public decoder error categories without coupling to full text.
func sameDecodeErrorKind(got, want error) bool {
	if got == nil {
		return want == nil
	}

	if want == nil {
		return false
	}

	for _, target := range []error{ErrInputTooShort, ErrUnexpectedEOF, ErrUnexpectedEOFBit} {
		gotMatch := errors.Is(got, target)
		wantMatch := errors.Is(want, target)

		if gotMatch || wantMatch {
			return gotMatch && wantMatch
		}
	}

	gotChecksumError := strings.HasPrefix(got.Error(), "checksum mismatch (")
	wantChecksumError := strings.HasPrefix(want.Error(), "checksum mismatch (")

	if !gotChecksumError || !wantChecksumError {
		return false
	}

	return strings.SplitN(got.Error(), ":", 2)[0] == strings.SplitN(want.Error(), ":", 2)[0]
}

// allowsValidationPrecedenceDifference lists slice input-length validation before token parsing.
func allowsValidationPrecedenceDifference(sliceErr error, encoded []byte) bool {
	return len(encoded) < 4 && errors.Is(sliceErr, ErrInputTooShort)
}

// assertDecodePathsEqual checks output and consumed-byte parity across public decoders.
func assertDecodePathsEqual(t *testing.T, want, encoded []byte, opts *Options) {
	t.Helper()

	got, consumed, err := DecompressBlock(encoded, len(want), opts)
	if err != nil {
		t.Fatal(err)
	}

	if consumed != len(encoded) || !bytes.Equal(got, want) {
		t.Fatalf("slice decode mismatch: consumed=%d encoded=%d", consumed, len(encoded))
	}

	dst := bytes.Repeat([]byte{0xa5}, len(want))
	intoConsumed, err := DecompressInto(dst, encoded, opts)

	if err != nil || intoConsumed != consumed || !bytes.Equal(dst, want) {
		t.Fatalf("DecompressInto mismatch: consumed=%d error=%v", intoConsumed, err)
	}

	got, consumed64, err := DecompressFromReader(bytes.NewReader(encoded), len(want), opts)
	if err != nil {
		t.Fatal(err)
	}

	if consumed64 != int64(len(encoded)) || !bytes.Equal(got, want) {
		t.Fatalf("reader decode mismatch: consumed=%d encoded=%d", consumed64, len(encoded))
	}

	var streamOut bytes.Buffer

	consumed64, err = DecompressToWriter(&streamOut, bytes.NewReader(encoded), len(want), opts)
	if err != nil {
		t.Fatal(err)
	}

	if consumed64 != int64(len(encoded)) || !bytes.Equal(streamOut.Bytes(), want) {
		t.Fatalf("writer decode mismatch: consumed=%d encoded=%d", consumed64, len(encoded))
	}
}
