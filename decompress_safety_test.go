// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/lzss

package lzss

import (
	"bytes"
	"errors"
	"fmt"
	"testing"
)

// TestMaxPossibleDecodedSize checks conservative bounds and overflow handling.
func TestMaxPossibleDecodedSize(t *testing.T) {
	maxInt := int(^uint(0) >> 1)

	for _, test := range []struct {
		name    string
		payload int
		min     int
		want    int
	}{
		{name: "default even", payload: 4, min: MinMatchDefault, want: 36},
		{name: "default odd", payload: 3, min: MinMatchDefault, want: 36},
		{name: "minmatch2", payload: 2, min: MinMatch2, want: 17},
		{name: "empty", payload: 0, min: MinMatchDefault, want: 0},
		{name: "overflow", payload: maxInt, min: MinMatchDefault, want: maxInt},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := maxPossibleDecodedSize(test.payload, test.min); got != test.want {
				t.Fatalf("maxPossibleDecodedSize()=%d want=%d", got, test.want)
			}
		})
	}
}

// TestSliceDecodeHugeOutputDoesNotAllocate rejects impossible sizes before allocation.
func TestSliceDecodeHugeOutputDoesNotAllocate(t *testing.T) {
	maxInt := int(^uint(0) >> 1)
	src := []byte{0x00, 0x00, 0x00, 0x00}

	for _, test := range []struct {
		name string
		opts *Options
	}{
		{name: "strict", opts: DefaultOptions()},
		{name: "lenient minmatch2", opts: &Options{MinMatchLength: MinMatch2}},
	} {
		t.Run(test.name, func(t *testing.T) {
			out, consumed, err := DecompressBlock(src, maxInt, test.opts)
			if out != nil {
				t.Fatalf("output=%v want nil", out)
			}

			if err == nil {
				t.Fatal("expected malformed input error")
			}

			if consumed != 3 {
				t.Fatalf("consumed=%d want=3", consumed)
			}

			if _, err := Decompress(src, maxInt, test.opts); !errors.Is(err, ErrUnexpectedEOFBit) {
				t.Fatalf("Decompress() error=%v want=%v", err, ErrUnexpectedEOFBit)
			}
		})
	}
}

// TestSlicePreflightMatchesDecoderSemantics compares the preflight path to direct decoding.
func TestSlicePreflightMatchesDecoderSemantics(t *testing.T) {
	for _, minMatch := range []int{MinMatch2, MinMatchDefault} {
		for _, verifyChecksum := range []bool{false, true} {
			for _, fill := range []byte{0x00, 0x55, 0xff} {
				for srcLen := 4; srcLen <= 12; srcLen++ {
					src := bytes.Repeat([]byte{fill}, srcLen)

					payloadLen := len(src) - 4
					outLen := maxPossibleDecodedSize(payloadLen, minMatch) + 1
					opts := normalizedOptions{
						checksum:       ChecksumSigned,
						verifyChecksum: verifyChecksum,
						minMatchLength: minMatch,
					}

					got, gotConsumed, gotErr := decompressFromSlice(src, outLen, opts)
					want := make([]byte, outLen)
					wantConsumed, _, wantErr := decompressFromSliceCore(
						want, src, minMatch, verifyChecksum,
					)

					name := fmt.Sprintf(
						"min=%d/verify=%t/fill=%02x/len=%d",
						minMatch, verifyChecksum, fill, srcLen,
					)
					t.Run(name, func(t *testing.T) {
						if gotConsumed != wantConsumed {
							t.Fatalf("consumed=%d want=%d", gotConsumed, wantConsumed)
						}

						if !sameDecodeError(gotErr, wantErr) {
							t.Fatalf("error=%v want=%v", gotErr, wantErr)
						}

						if gotErr == nil && !bytes.Equal(got, want) {
							t.Fatalf("output=%x want=%x", got, want)
						}
					})
				}
			}
		}
	}
}

// sameDecodeError compares sentinel identity and formatted checksum errors.
func sameDecodeError(got, want error) bool {
	if got == nil {
		return want == nil
	}

	if want == nil {
		return false
	}

	for _, target := range []error{
		ErrInputTooShort,
		ErrUnexpectedEOF,
		ErrUnexpectedEOFBit,
	} {
		if errors.Is(got, target) != errors.Is(want, target) {
			return false
		}
	}

	return got.Error() == want.Error()
}
