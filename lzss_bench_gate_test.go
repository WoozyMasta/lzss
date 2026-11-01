// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/lzss

package lzss

import (
	"bufio"
	"bytes"
	"fmt"
	"image"
	"io"
	"os"
	"testing"
)

const (
	// textCorpusSize is the size of the generated text benchmark corpus.
	textCorpusSize = 8 << 20
	// smallInputSize is the size of the small streamed benchmark input.
	smallInputSize = 64 << 10
	// pixelWidth is the width of the generated image benchmark corpus.
	pixelWidth = 1024
	// pixelHeight is the height of the generated image benchmark corpus.
	pixelHeight = 1024
)

// benchmarkBytesSink keeps decoded and compressed output observable.
var benchmarkBytesSink []byte

// BenchmarkTextCorpus tracks config-text LZSS workloads.
// It was added after PBO profiling exposed a regression on large streamed files;
// the synthetic fixture preserves that input shape without depending on the consumer module.
func BenchmarkTextCorpus(b *testing.B) {
	large := newTextConfigCorpus(textCorpusSize)
	small := large[:smallInputSize]
	compressOpts := DefaultCompressOptions()
	decodeOpts := DefaultOptions()

	smallEncoded, err := Compress(small, compressOpts)
	if err != nil {
		b.Fatal(err)
	}

	smallDecoded, err := Decompress(smallEncoded, len(small), decodeOpts)
	if err != nil {
		b.Fatal(err)
	}

	if !bytes.Equal(smallDecoded, small) {
		b.Fatal("small text fixture failed to round-trip")
	}

	b.Run("Compress/SliceSmallEntry", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(small)))
		b.ResetTimer()

		for i := 0; i < b.N; i++ {
			out, err := Compress(small, compressOpts)
			if err != nil {
				b.Fatal(err)
			}

			benchmarkBytesSink = out
		}

		b.ReportMetric(compressionRatio(smallEncoded, small), "ratio")
	})

	var encoded bytes.Buffer

	consumed, written, err := CompressToWriter(&encoded, bytes.NewReader(large), compressOpts)
	if err != nil {
		b.Fatal(err)
	}

	if consumed != int64(len(large)) || written != int64(encoded.Len()) {
		b.Fatalf(
			"stream fixture consumed=%d written=%d; input=%d output=%d",
			consumed, written, len(large), encoded.Len(),
		)
	}

	largeDecoded, _, err := DecompressBlock(encoded.Bytes(), len(large), decodeOpts)
	if err != nil {
		b.Fatal(err)
	}

	if !bytes.Equal(largeDecoded, large) {
		b.Fatal("large text fixture failed to round-trip")
	}

	b.Run("Compress/StreamLarge", func(b *testing.B) {
		reader := bytes.NewReader(large)

		b.ReportAllocs()
		b.SetBytes(int64(len(large)))
		b.ResetTimer()

		for i := 0; i < b.N; i++ {
			reader.Reset(large)

			if _, _, err := CompressToWriter(io.Discard, reader, compressOpts); err != nil {
				b.Fatal(err)
			}
		}

		b.ReportMetric(compressionRatio(encoded.Bytes(), large), "ratio")
	})

	b.Run("Decompress/BlockLarge", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(large)))
		b.ResetTimer()

		for i := 0; i < b.N; i++ {
			out, _, err := DecompressBlock(encoded.Bytes(), len(large), decodeOpts)
			if err != nil {
				b.Fatal(err)
			}

			benchmarkBytesSink = out
		}
	})

	b.Run("Decompress/ReaderLarge", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(large)))
		b.ResetTimer()

		for i := 0; i < b.N; i++ {
			reader := bufio.NewReaderSize(bytes.NewReader(encoded.Bytes()), WindowSize)

			out, _, err := DecompressFromReader(reader, len(large), decodeOpts)
			if err != nil {
				b.Fatal(err)
			}

			benchmarkBytesSink = out
		}
	})

	b.Run("Decompress/WriterLarge", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(large)))
		b.ResetTimer()

		for i := 0; i < b.N; i++ {
			reader := bufio.NewReaderSize(bytes.NewReader(encoded.Bytes()), WindowSize)
			if _, err := DecompressToWriter(io.Discard, reader, len(large), decodeOpts); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// BenchmarkExternalTextStream measures a caller-provided text corpus in memory.
// It was added as the final PBO regression gate after real config profiling;
// set LZSS_BENCH_CORPUS to keep the source file external and exclude file I/O.
func BenchmarkExternalTextStream(b *testing.B) {
	path := os.Getenv("LZSS_BENCH_CORPUS")
	if path == "" {
		b.Skip("set LZSS_BENCH_CORPUS to a structured text file")
	}

	src, err := os.ReadFile(path) // #nosec G703 // the benchmark path is explicitly caller-configured.
	if err != nil {
		b.Fatalf("read benchmark corpus: %v", err)
	}

	reader := bytes.NewReader(src)
	opts := DefaultCompressOptions()

	var encoded bytes.Buffer

	b.ReportAllocs()
	b.SetBytes(int64(len(src)))
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		reader.Reset(src)

		encoded = bytes.Buffer{}
		if _, _, err := CompressToWriter(&encoded, reader, opts); err != nil {
			b.Fatal(err)
		}
	}

	b.ReportMetric(compressionRatio(encoded.Bytes(), src), "ratio")
}

// BenchmarkPixelBuffer tracks signed-checksum LZSS over image bytes.
// It was added for PAA integration, where BGRA input, SearchLimit 2048, and reusable buffers matter;
// pixel encoding stays outside the benchmark to isolate LZSS.
func BenchmarkPixelBuffer(b *testing.B) {
	raw := newBGRAImageCorpus()
	compressOpts := &CompressOptions{
		Checksum:    ChecksumSigned,
		SearchLimit: 2048,
	}
	decodeOpts := SignedLenientOptions()

	encoded, err := Compress(raw, compressOpts)
	if err != nil {
		b.Fatal(err)
	}

	decoded, err := Decompress(encoded, len(raw), &Options{
		Checksum:       ChecksumSigned,
		VerifyChecksum: true,
	})
	if err != nil {
		b.Fatal(err)
	}

	if !bytes.Equal(decoded, raw) {
		b.Fatal("pixel fixture failed to round-trip")
	}

	b.Run("BGRA/Compress", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(raw)))
		b.ResetTimer()

		for i := 0; i < b.N; i++ {
			out, err := Compress(raw, compressOpts)
			if err != nil {
				b.Fatal(err)
			}

			benchmarkBytesSink = out
		}

		b.ReportMetric(compressionRatio(encoded, raw), "ratio")
	})

	b.Run("BGRA/AppendCompressReuse", func(b *testing.B) {
		out := make([]byte, 0, len(raw)+(len(raw)+7)/8+4+64)

		b.ReportAllocs()
		b.SetBytes(int64(len(raw)))
		b.ResetTimer()

		for i := 0; i < b.N; i++ {
			out, err = AppendCompress(out[:0], raw, compressOpts)
			if err != nil {
				b.Fatal(err)
			}
		}

		benchmarkBytesSink = out
		b.ReportMetric(compressionRatio(out, raw), "ratio")
		b.ReportMetric(float64(cap(out)), "retained-B")
	})

	b.Run("BGRA/Decompress", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(raw)))
		b.ResetTimer()

		for i := 0; i < b.N; i++ {
			out, err := Decompress(encoded, len(raw), decodeOpts)
			if err != nil {
				b.Fatal(err)
			}

			benchmarkBytesSink = out
		}
	})

	b.Run("BGRA/DecompressIntoReuse", func(b *testing.B) {
		out := make([]byte, len(raw))

		b.ReportAllocs()
		b.SetBytes(int64(len(raw)))
		b.ResetTimer()

		for i := 0; i < b.N; i++ {
			if _, err := DecompressInto(out, encoded, decodeOpts); err != nil {
				b.Fatal(err)
			}
		}

		benchmarkBytesSink = out
		b.ReportMetric(float64(cap(out)), "retained-B")
	})
}

// newTextConfigCorpus builds deterministic config-like text without consumer dependencies.
func newTextConfigCorpus(size int) []byte {
	var corpus bytes.Buffer

	corpus.Grow(size)

	for index := 0; corpus.Len() < size; index++ {
		_, _ = fmt.Fprintf(&corpus, `class Entity_%06d {
 class Item_%06d {
  enabled = true;
  displayName = "Supply Container %06d";
  model = "\assets\props\container_%02d.mesh";
  simulation = "static";
  durability = %d;
  mass = %d;
  hiddenSelections[] = {"body", "detail"};
  hiddenSelectionsTextures[] = {"\assets\textures\container.tex", "\assets\textures\container_detail.tex"};
  class Contents { class Item_%02d { name = "Map"; count = %d; }; }
 };
};
`,
			index,
			index,
			index,
			index%32,
			30+index%70,
			500+index%3000,
			index%100,
			1+index%12,
		)
	}

	return corpus.Bytes()[:size]
}

// newBGRAImageCorpus builds an NRGBA gradient and converts its pixels to BGRA order.
func newBGRAImageCorpus() []byte {
	img := image.NewNRGBA(image.Rect(0, 0, pixelWidth, pixelHeight))
	for y := range pixelHeight {
		for x := range pixelWidth {
			index := (y*pixelWidth + x) * 4
			img.Pix[index] = uint8((x * 255) / (pixelWidth - 1))
			img.Pix[index+1] = uint8((y * 255) / (pixelHeight - 1))
			img.Pix[index+2] = uint8(((x + y) * 255) / (pixelWidth + pixelHeight - 2))
			img.Pix[index+3] = uint8((x ^ y) & 0xff)
		}
	}

	bgra := make([]byte, len(img.Pix))
	for index := 0; index < len(img.Pix); index += 4 {
		bgra[index] = img.Pix[index+2]
		bgra[index+1] = img.Pix[index+1]
		bgra[index+2] = img.Pix[index]
		bgra[index+3] = img.Pix[index+3]
	}

	return bgra
}
