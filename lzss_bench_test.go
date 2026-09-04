// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Maxim Levchenko (WoozyMasta)
// Source: github.com/woozymasta/lzss

package lzss

import (
	"bytes"
	"encoding/binary"
	"io"
	"math/rand"
	"strconv"
	"testing"
)

const benchmarkCorpusSize = 64 * 1024

// benchmarkCorpus names one deterministic benchmark input.
type benchmarkCorpus struct {
	name string
	data []byte
}

var benchmarkCorpora = newBenchmarkCorpora()

// benchmarkChecksumSink keeps checksum results observable in benchmarks.
var benchmarkChecksumSink int32

// newBenchmarkCorpora builds deterministic inputs for distinct codec workloads.
func newBenchmarkCorpora() []benchmarkCorpus {
	incompressible := make([]byte, benchmarkCorpusSize)
	_, _ = rand.New(rand.NewSource(1)).Read(incompressible)

	longDistance := make([]byte, 0, benchmarkCorpusSize)
	for len(longDistance) < benchmarkCorpusSize {
		block := make([]byte, 3072)
		_, _ = rand.New(rand.NewSource(int64(len(longDistance) + 1))).Read(block)
		longDistance = append(longDistance, block...)
		longDistance = append(longDistance, block...)
	}

	return []benchmarkCorpus{
		{name: "text", data: bytes.Repeat([]byte("Lorem ipsum dolor sit amet, consectetur adipiscing elit. "), 1150)[:benchmarkCorpusSize]},
		{name: "repetitive", data: bytes.Repeat([]byte("A"), benchmarkCorpusSize)},
		{name: "periodic-ab", data: repeatPattern([]byte("AB"), benchmarkCorpusSize)},
		{name: "periodic-abc", data: repeatPattern([]byte("ABC"), benchmarkCorpusSize)},
		{name: "short-runs", data: makeShortRuns(benchmarkCorpusSize)},
		{name: "incompressible", data: incompressible},
		{name: "long-distance", data: longDistance[:benchmarkCorpusSize]},
	}
}

// repeatPattern fills a buffer with a repeated byte pattern.
func repeatPattern(pattern []byte, length int) []byte {
	data := make([]byte, length)
	for index := range data {
		data[index] = pattern[index%len(pattern)]
	}

	return data
}

// makeShortRuns builds a deterministic input with frequent short repeated runs.
func makeShortRuns(length int) []byte {
	data := make([]byte, length)
	for index := range data {
		data[index] = byte((index / 4) % 16)
	}

	return data
}

func BenchmarkCompressCorpus(b *testing.B) {
	for _, corpus := range benchmarkCorpora {
		b.Run(corpus.name, func(b *testing.B) {
			opts := DefaultCompressOptions()
			encoded, err := Compress(corpus.data, opts)
			if err != nil {
				b.Fatal(err)
			}

			b.ReportAllocs()
			b.SetBytes(int64(len(corpus.data)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_, _ = Compress(corpus.data, opts)
			}
			b.ReportMetric(compressionRatio(encoded, corpus.data), "ratio")
		})
	}
}

func BenchmarkCompressMatchLengthCorpora(b *testing.B) {
	for _, corpus := range benchmarkCorpora {
		if corpus.name != "text" && corpus.name != "repetitive" && corpus.name != "incompressible" && corpus.name != "long-distance" {
			continue
		}

		for _, minMatch := range []int{MinMatch2, MinMatchDefault} {
			opts := &CompressOptions{
				Checksum:       ChecksumUnsigned,
				SearchLimit:    2048,
				MinMatchLength: minMatch,
			}
			b.Run(corpus.name+"/min-match="+strconv.Itoa(minMatch), func(b *testing.B) {
				benchmarkCompressInput(b, corpus.data, opts)
			})
		}
	}
}

func BenchmarkHashAdversarial(b *testing.B) {
	data := newHashAdversarialCorpus(benchmarkCorpusSize)
	for _, minMatch := range []int{MinMatch2, MinMatchDefault} {
		opts := &CompressOptions{
			Checksum:       ChecksumUnsigned,
			SearchLimit:    2048,
			MinMatchLength: minMatch,
		}
		b.Run("min-match="+strconv.Itoa(minMatch), func(b *testing.B) {
			benchmarkCompressInput(b, data, opts)
		})
	}
}

// benchmarkCompressInput measures slice compression with a fixed option set.
func benchmarkCompressInput(b *testing.B, data []byte, opts *CompressOptions) {
	b.Helper()
	encoded, err := Compress(data, opts)
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = Compress(data, opts)
	}
	b.ReportMetric(compressionRatio(encoded, data), "ratio")
}

// newHashAdversarialCorpus creates colliding two-byte prefixes with varied high nibbles.
func newHashAdversarialCorpus(length int) []byte {
	data := make([]byte, length)
	values := rand.New(rand.NewSource(17))
	for index := 0; index+1 < len(data); index += 2 {
		data[index] = byte(values.Intn(16) << 4)
		data[index+1] = 0x55
	}

	return data
}

func BenchmarkCompressToWriterCorpus(b *testing.B) {
	for _, corpus := range benchmarkCorpora {
		b.Run(corpus.name, func(b *testing.B) {
			opts := DefaultCompressOptions()
			var encoded bytes.Buffer
			_, _, err := CompressToWriter(&encoded, bytes.NewReader(corpus.data), opts)
			if err != nil {
				b.Fatal(err)
			}

			reader := bytes.NewReader(corpus.data)
			b.ReportAllocs()
			b.SetBytes(int64(len(corpus.data)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				reader.Reset(corpus.data)
				_, _, _ = CompressToWriter(io.Discard, reader, opts)
			}
			b.ReportMetric(compressionRatio(encoded.Bytes(), corpus.data), "ratio")
		})
	}
}

// BenchmarkCompressToWriterLiteralsOnly measures large literal-only stream inputs.
func BenchmarkCompressToWriterLiteralsOnly(b *testing.B) {
	for _, size := range []int{benchmarkCorpusSize, 1 << 20} {
		data := make([]byte, size)
		_, _ = rand.New(rand.NewSource(int64(size))).Read(data)

		for _, readSize := range []int{1, 3, 7, 8, 4096} {
			name := strconv.Itoa(size) + "/read=" + strconv.Itoa(readSize)
			b.Run(name, func(b *testing.B) {
				opts := &CompressOptions{Checksum: ChecksumUnsigned, SearchLimit: 0}
				encoded, err := Compress(data, opts)
				if err != nil {
					b.Fatal(err)
				}
				reader := &maxChunkReader{data: data, size: readSize}
				b.ReportAllocs()
				b.SetBytes(int64(len(data)))
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					reader.pos = 0
					_, _, _ = CompressToWriter(io.Discard, reader, opts)
				}
				b.ReportMetric(compressionRatio(encoded, data), "ratio")
			})
		}
	}
}

func BenchmarkCompressSearchLimit(b *testing.B) {
	for _, corpus := range benchmarkCorpora {
		if corpus.name != "text" && corpus.name != "incompressible" {
			continue
		}

		for _, limit := range []int{0, 64, 256, 1024, 2048, 4096} {
			opts := &CompressOptions{Checksum: ChecksumUnsigned, SearchLimit: limit}
			encoded, err := Compress(corpus.data, opts)
			if err != nil {
				b.Fatal(err)
			}

			b.Run(corpus.name+"/limit="+strconv.Itoa(limit), func(b *testing.B) {
				b.ReportAllocs()
				b.SetBytes(int64(len(corpus.data)))
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					_, _ = Compress(corpus.data, opts)
				}
				b.ReportMetric(compressionRatio(encoded, corpus.data), "ratio")
			})
		}
	}
}

func BenchmarkDecompressCorpus(b *testing.B) {
	for _, corpus := range benchmarkCorpora {
		for _, verify := range []bool{true, false} {
			opts := &Options{Checksum: ChecksumUnsigned, VerifyChecksum: verify}
			encoded, err := Compress(corpus.data, benchmarkEncodeOptions(corpus.name))
			if err != nil {
				b.Fatal(err)
			}

			b.Run(corpus.name+"/verify="+strconv.FormatBool(verify), func(b *testing.B) {
				b.ReportAllocs()
				b.SetBytes(int64(len(corpus.data)))
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					_, _, _ = DecompressBlock(encoded, len(corpus.data), opts)
				}
			})
		}
	}
}

func BenchmarkDecompressFromReaderCorpus(b *testing.B) {
	benchmarkReaderDecode(b, func(encoded []byte, outLen int, opts *Options) {
		reader := bytes.NewReader(encoded)
		_, _, _ = DecompressFromReader(reader, outLen, opts)
	})
}

func BenchmarkDecompressToWriterCorpus(b *testing.B) {
	benchmarkReaderDecode(b, func(encoded []byte, outLen int, opts *Options) {
		reader := bytes.NewReader(encoded)
		_, _ = DecompressToWriter(io.Discard, reader, outLen, opts)
	})
}

// benchmarkReaderDecode runs reader-based decode implementations over all corpora.
func benchmarkReaderDecode(b *testing.B, decode func([]byte, int, *Options)) {
	b.Helper()

	for _, corpus := range benchmarkCorpora {
		for _, verify := range []bool{true, false} {
			opts := &Options{Checksum: ChecksumUnsigned, VerifyChecksum: verify}
			encoded, err := Compress(corpus.data, benchmarkEncodeOptions(corpus.name))
			if err != nil {
				b.Fatal(err)
			}

			b.Run(corpus.name+"/verify="+strconv.FormatBool(verify), func(b *testing.B) {
				b.ReportAllocs()
				b.SetBytes(int64(len(corpus.data)))
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					decode(encoded, len(corpus.data), opts)
				}
			})
		}
	}
}

func BenchmarkChecksum(b *testing.B) {
	sizes := []int{0, 1, 8, 16, 32, 64, 256, 4 << 10, 64 << 10, 1 << 20}
	for _, size := range sizes {
		data := make([]byte, size)
		if size == benchmarkCorpusSize {
			data = benchmarkCorpora[2].data
		} else {
			_, _ = rand.New(rand.NewSource(int64(size + 1))).Read(data)
		}

		for _, mode := range []string{"unsigned", "signed"} {
			for _, implementation := range []string{"pure", "sse2", "production"} {
				b.Run(strconv.Itoa(size)+"/"+mode+"/"+implementation, func(b *testing.B) {
					b.SetBytes(int64(len(data)))
					b.ReportAllocs()
					switch mode {
					case "unsigned":
						switch implementation {
						case "pure":
							for i := 0; i < b.N; i++ {
								benchmarkChecksumSink += sumUnsignedPure(data)
							}
						case "sse2":
							for i := 0; i < b.N; i++ {
								benchmarkChecksumSink += sumUnsignedSSE2(data)
							}
						case "production":
							for i := 0; i < b.N; i++ {
								benchmarkChecksumSink += sumUnsigned(data)
							}
						}

					case "signed":
						switch implementation {
						case "pure":
							for i := 0; i < b.N; i++ {
								benchmarkChecksumSink += sumSignedPure(data)
							}
						case "sse2":
							for i := 0; i < b.N; i++ {
								benchmarkChecksumSink += sumSignedSSE2(data)
							}
						case "production":
							for i := 0; i < b.N; i++ {
								benchmarkChecksumSink += sumSigned(data)
							}
						}
					}
				})
			}
		}
	}
}

func BenchmarkDecompressChecksumMode(b *testing.B) {
	data := benchmarkCorpora[2].data

	for _, checksum := range []ChecksumMode{ChecksumUnsigned, ChecksumSigned} {
		name := "unsigned"
		if checksum == ChecksumSigned {
			name = "signed"
		}

		encoded, err := Compress(data, &CompressOptions{Checksum: checksum, SearchLimit: 0})
		if err != nil {
			b.Fatal(err)
		}
		opts := &Options{Checksum: checksum, VerifyChecksum: true}

		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(data)))
			for i := 0; i < b.N; i++ {
				_, _, _ = DecompressBlock(encoded, len(data), opts)
			}
		})
	}
}

func BenchmarkDecompressOverlapBackref(b *testing.B) {
	encoded := makeOverlapBackrefBlock(benchmarkCorpusSize)
	opts := DefaultOptions()

	b.Run("slice", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(benchmarkCorpusSize)
		for i := 0; i < b.N; i++ {
			_, _, _ = DecompressBlock(encoded, benchmarkCorpusSize, opts)
		}
	})
	b.Run("writer", func(b *testing.B) {
		reader := bytes.NewReader(encoded)
		b.ReportAllocs()
		b.SetBytes(benchmarkCorpusSize)
		for i := 0; i < b.N; i++ {
			reader.Reset(encoded)
			_, _ = DecompressToWriter(io.Discard, reader, benchmarkCorpusSize, opts)
		}
	})

	wrapRaw, wrapEncoded := makeWindowWrapBackrefBlock(benchmarkCorpusSize)
	decoded, _, err := DecompressBlock(wrapEncoded, len(wrapRaw), opts)
	if err != nil {
		b.Fatal(err)
	}
	if !bytes.Equal(decoded, wrapRaw) {
		b.Fatal("window-wrap benchmark block decoded incorrectly")
	}

	b.Run("window-wrap/writer", func(b *testing.B) {
		reader := bytes.NewReader(wrapEncoded)
		b.ReportAllocs()
		b.SetBytes(int64(len(wrapRaw)))
		for i := 0; i < b.N; i++ {
			reader.Reset(wrapEncoded)
			_, _ = DecompressToWriter(io.Discard, reader, len(wrapRaw), opts)
		}
	})
}

// benchmarkEncodeOptions avoids expensive match search when preparing literal-heavy decode input.
func benchmarkEncodeOptions(corpus string) *CompressOptions {
	opts := DefaultCompressOptions()
	if corpus == "incompressible" {
		opts.SearchLimit = 0
	}
	return opts
}

// compressionRatio returns encoded size divided by raw size.
func compressionRatio(encoded, raw []byte) float64 {
	return float64(len(encoded)) / float64(len(raw))
}

// makeOverlapBackrefBlock builds a valid block dominated by overlapping back-references.
func makeOverlapBackrefBlock(outLen int) []byte {
	const (
		literal = byte('A')
		length  = MaxMatch
	)

	out := make([]byte, 0, outLen/length*2)
	produced := 0
	for produced < outLen {
		flagPos := len(out)
		out = append(out, 0)
		var flags byte

		for bit := 0; bit < FlagBits && produced < outLen; bit++ {
			if produced == 0 {
				flags |= 1 << bit
				out = append(out, literal)
				produced++
				continue
			}

			out = append(out, 1, length-MinMatchDefault)
			produced += length
		}
		out[flagPos] = flags
	}

	var checksum [4]byte
	binary.LittleEndian.PutUint32(checksum[:], uint32(literal)*uint32(outLen))
	return append(out, checksum[:]...)
}

// makeWindowWrapBackrefBlock builds repeated distance-8 matches across the history ring boundary.
func makeWindowWrapBackrefBlock(outLen int) ([]byte, []byte) {
	raw := repeatPattern([]byte("ABCDEFGH"), outLen)
	payload := make([]byte, 0, outLen)
	produced := 0
	for produced < outLen {
		flagPos := len(payload)
		payload = append(payload, 0)
		var flags byte

		for bit := 0; bit < FlagBits && produced < outLen; bit++ {
			if produced < WindowSize {
				flags |= 1 << bit
				payload = append(payload, raw[produced])
				produced++
				continue
			}

			payload = append(payload, 8, MaxMatch-MinMatchDefault)
			produced += MaxMatch
		}
		payload[flagPos] = flags
	}

	return raw, appendChecksum(payload, raw, ChecksumUnsigned)
}
