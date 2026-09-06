// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Maxim Levchenko (WoozyMasta)
// Source: github.com/woozymasta/lzss

package lzss

import (
	"bytes"
	"errors"
	"math/rand"
	"testing"
)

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

func BenchmarkRepeatedBufferReuse(b *testing.B) {
	for _, size := range []int{64, 4 << 10, 64 << 10} {
		for _, compressible := range []bool{true, false} {
			name := "incompressible"
			src := make([]byte, size)
			if compressible {
				name = "compressible"
				for index := range src {
					src[index] = "abcdefg"[index%7]
				}
			} else {
				_, _ = rand.New(rand.NewSource(1)).Read(src)
			}

			encoded, err := Compress(src, nil)
			if err != nil {
				b.Fatal(err)
			}

			b.Run(name+"/"+reusableBufferSizeName(size)+"/compress-allocated", func(b *testing.B) {
				b.ReportAllocs()
				b.SetBytes(int64(size))
				b.ResetTimer()
				for range b.N {
					_, _ = Compress(src, nil)
				}
			})
			b.Run(name+"/"+reusableBufferSizeName(size)+"/compress-reused", func(b *testing.B) {
				buf := make([]byte, 0, size+(size+7)/8+68)
				b.ReportAllocs()
				b.SetBytes(int64(size))
				b.ResetTimer()
				for range b.N {
					buf = buf[:0]
					buf, _ = AppendCompress(buf, src, nil)
				}
				b.ReportMetric(float64(len(encoded)), "encoded-B")
				b.ReportMetric(float64(cap(buf)), "retained-B")
			})
			b.Run(name+"/"+reusableBufferSizeName(size)+"/decompress-allocated", func(b *testing.B) {
				b.ReportAllocs()
				b.SetBytes(int64(size))
				b.ResetTimer()
				for range b.N {
					_, _ = Decompress(encoded, size, nil)
				}
			})
			b.Run(name+"/"+reusableBufferSizeName(size)+"/decompress-reused", func(b *testing.B) {
				buf := make([]byte, size)
				b.ReportAllocs()
				b.SetBytes(int64(size))
				b.ResetTimer()
				for range b.N {
					_, _ = DecompressInto(buf, encoded, nil)
				}
			})
		}
	}
}

func reusableBufferSizeName(size int) string {
	switch size {
	case 64:
		return "64B"
	case 4 << 10:
		return "4K"
	default:
		return "64K"
	}
}
