// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/lzss

package lzss

import (
	"bytes"
	"errors"
	"testing"
)

// TestAppendCompressMatchesCompress
// checks appended compression matches Compress and preserves the destination prefix.
func TestAppendCompressMatchesCompress(t *testing.T) {
	for _, corpus := range benchmarkCorpora {
		for _, test := range []struct {
			name string
			opts *CompressOptions
		}{
			{name: "default", opts: DefaultCompressOptions()},
			{name: "signed-literals", opts: &CompressOptions{Checksum: ChecksumSigned, SearchLimit: 0}},
		} {
			t.Run(corpus.name+"/"+test.name, func(t *testing.T) {
				want, err := Compress(corpus.data, test.opts)
				if err != nil {
					t.Fatal(err)
				}

				prefix := []byte("prefix")

				got, err := AppendCompress(append([]byte(nil), prefix...), corpus.data, test.opts)
				if err != nil {
					t.Fatal(err)
				}

				if !bytes.Equal(got[:len(prefix)], prefix) {
					t.Fatalf("prefix changed: got %q, want %q", got[:len(prefix)], prefix)
				}

				if !bytes.Equal(got[len(prefix):], want) {
					t.Fatal("appended encoding differs from Compress output")
				}
			})
		}
	}
}

// TestAppendCompressValidationPreservesDst
// checks validation failures leave the destination unchanged.
func TestAppendCompressValidationPreservesDst(t *testing.T) {
	dst := []byte("prefix")

	for _, test := range []struct {
		name string
		src  []byte
		opts *CompressOptions
		want error
	}{
		{name: "empty", opts: nil, want: ErrEmptyInput},
		{name: "invalid options", src: []byte("data"), opts: &CompressOptions{Checksum: -1}, want: ErrInvalidChecksumMode},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := AppendCompress(dst, test.src, test.opts)
			if !errors.Is(err, test.want) {
				t.Fatalf("AppendCompress() error = %v, want %v", err, test.want)
			}

			if !bytes.Equal(got, dst) {
				t.Fatalf("AppendCompress() changed dst: got %q, want %q", got, dst)
			}
		})
	}
}

// TestDecompressIntoMatchesDecompressBlock
// checks destination-buffer decoding matches block decoding.
func TestDecompressIntoMatchesDecompressBlock(t *testing.T) {
	for _, corpus := range benchmarkCorpora {
		t.Run(corpus.name, func(t *testing.T) {
			encoded, err := Compress(corpus.data, nil)
			if err != nil {
				t.Fatal(err)
			}

			src := append(append([]byte(nil), encoded...), 0xaa, 0xbb)

			want, wantConsumed, err := DecompressBlock(src, len(corpus.data), nil)
			if err != nil {
				t.Fatal(err)
			}

			got := make([]byte, len(corpus.data))

			consumed, err := DecompressInto(got, src, nil)
			if err != nil {
				t.Fatal(err)
			}

			if consumed != wantConsumed {
				t.Fatalf("consumed = %d, want %d", consumed, wantConsumed)
			}

			if !bytes.Equal(got, want) {
				t.Fatal("decoded output differs from DecompressBlock")
			}
		})
	}
}

// TestDecompressIntoChecksumError
// checks destination-buffer decoding reports checksum errors after writing output.
func TestDecompressIntoChecksumError(t *testing.T) {
	src, err := Compress([]byte("checksum"), nil)
	if err != nil {
		t.Fatal(err)
	}

	src[len(src)-1] ^= 1
	dst := make([]byte, len("checksum"))

	consumed, err := DecompressInto(dst, src, nil)
	if err == nil || consumed != len(src) {
		t.Fatalf("DecompressInto() = (%d, %v), want checksum error after consuming %d bytes", consumed, err, len(src))
	}

	if string(dst) != "checksum" {
		t.Fatalf("decoded dst = %q, want %q", dst, "checksum")
	}
}
