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

// TestAppendCompressReusesExactOutputCapacity checks reuse without worst-case spare capacity.
func TestAppendCompressReusesExactOutputCapacity(t *testing.T) {
	for _, test := range []struct {
		name string
		src  []byte
		opts *CompressOptions
	}{
		{
			name: "literals",
			src:  bytes.Repeat([]byte("AB"), 256),
			opts: &CompressOptions{SearchLimit: 0},
		},
		{
			name: "matches",
			src:  bytes.Repeat([]byte("AB"), 256),
			opts: DefaultCompressOptions(),
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			want, err := Compress(test.src, test.opts)
			if err != nil {
				t.Fatal(err)
			}

			prefix := []byte("prefix")
			backing := make([]byte, len(prefix), len(prefix)+len(want))
			copy(backing, prefix)

			var (
				got       []byte
				appendErr error
			)

			allocs := testing.AllocsPerRun(100, func() {
				got, appendErr = AppendCompress(backing, test.src, test.opts)
			})

			if appendErr != nil {
				t.Fatal(appendErr)
			}

			if allocs != 0 {
				t.Fatalf("allocations per call=%g want=0", allocs)
			}

			if &got[0] != &backing[0] {
				t.Fatal("AppendCompress replaced a sufficiently sized destination")
			}

			if !bytes.Equal(got[:len(prefix)], prefix) || !bytes.Equal(got[len(prefix):], want) {
				t.Fatal("appended output or existing prefix differs")
			}
		})
	}
}

// TestCompressLiteralGroupBoundaries checks literal flags for every tail size and full group.
func TestCompressLiteralGroupBoundaries(t *testing.T) {
	input := make([]byte, 17)
	for index := range input {
		input[index] = byte(index*13 + 7)
	}

	for length := 1; length <= len(input); length++ {
		for _, checksum := range []ChecksumMode{ChecksumUnsigned, ChecksumSigned} {
			t.Run(fmt.Sprintf("len=%d/checksum=%d", length, checksum), func(t *testing.T) {
				src := input[:length]
				opts := &CompressOptions{Checksum: checksum, SearchLimit: 0}

				got, err := Compress(src, opts)
				if err != nil {
					t.Fatal(err)
				}

				var want bytes.Buffer

				read, written, err := CompressToWriter(&want, bytes.NewReader(src), opts)
				if err != nil {
					t.Fatal(err)
				}

				if read != int64(length) || written != int64(want.Len()) {
					t.Fatalf("stream counters=(%d,%d), want=(%d,%d)",
						read, written, length, want.Len(),
					)
				}

				if !bytes.Equal(got, want.Bytes()) {
					t.Fatalf("slice output=%x, want stream output=%x", got, want.Bytes())
				}
			})
		}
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
