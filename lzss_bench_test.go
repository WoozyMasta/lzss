// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Maxim Levchenko (WoozyMasta)
// Source: github.com/woozymasta/lzss

package lzss

import (
	"bufio"
	"bytes"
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

func BenchmarkHashAdversarial(b *testing.B) {
	data := newHashAdversarialCorpus(benchmarkCorpusSize)
	for _, minMatch := range []int{MinMatch2, MinMatchDefault} {
		opts := &CompressOptions{
			Checksum:       ChecksumUnsigned,
			SearchLimit:    2048,
			MinMatchLength: minMatch,
		}
		name := "min-match=" + strconv.Itoa(minMatch)
		b.Run(name, func(b *testing.B) {
			benchmarkCompressInput(b, data, opts)
		})
		b.Run("stream-"+name, func(b *testing.B) {
			benchmarkCompressStreamInput(b, data, opts)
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

// benchmarkCompressStreamInput measures stream compression for a fixed option set.
func benchmarkCompressStreamInput(b *testing.B, data []byte, opts *CompressOptions) {
	b.Helper()
	var encoded bytes.Buffer
	if _, _, err := CompressToWriter(&encoded, bytes.NewReader(data), opts); err != nil {
		b.Fatal(err)
	}

	reader := bytes.NewReader(data)
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		reader.Reset(data)
		_, _, _ = CompressToWriter(io.Discard, reader, opts)
	}
	b.ReportMetric(compressionRatio(encoded.Bytes(), data), "ratio")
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
		if !isPrimaryBenchmarkCorpus(corpus.name) {
			continue
		}

		b.Run(corpus.name, func(b *testing.B) {
			benchmarkCompressToWriterCorpus(b, corpus, ChecksumUnsigned)
		})
		b.Run(corpus.name+"/signed", func(b *testing.B) {
			benchmarkCompressToWriterCorpus(b, corpus, ChecksumSigned)
		})
	}
}

// benchmarkCompressToWriterCorpus measures stream compression for one corpus and checksum mode.
func benchmarkCompressToWriterCorpus(b *testing.B, corpus benchmarkCorpus, checksum ChecksumMode) {
	b.Helper()
	opts := DefaultCompressOptions()
	opts.Checksum = checksum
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
}

// BenchmarkCompressToWriterLiteralsOnly measures large literal-only stream inputs.
func BenchmarkCompressToWriterLiteralsOnly(b *testing.B) {
	data := make([]byte, 1<<20)
	_, _ = rand.New(rand.NewSource(int64(len(data)))).Read(data)
	opts := &CompressOptions{Checksum: ChecksumUnsigned, SearchLimit: 0}
	encoded, err := Compress(data, opts)
	if err != nil {
		b.Fatal(err)
	}
	b.Run("1048576/read=4096", func(b *testing.B) {
		reader := &maxChunkReader{data: data, size: 4096}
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

func BenchmarkDecompressCorpus(b *testing.B) {
	for _, corpus := range benchmarkCorpora {
		if !isPrimaryBenchmarkCorpus(corpus.name) {
			continue
		}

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

func BenchmarkDecompressToWriterSectionReader(b *testing.B) {
	corpus := benchmarkCorpora[6]
	encoded, err := Compress(corpus.data, benchmarkEncodeOptions(corpus.name))
	if err != nil {
		b.Fatal(err)
	}
	opts := DefaultOptions()
	b.ReportAllocs()
	b.SetBytes(int64(len(corpus.data)))
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		reader := bufio.NewReader(io.NewSectionReader(bytes.NewReader(encoded), 0, int64(len(encoded))))
		_, _ = DecompressToWriter(io.Discard, reader, len(corpus.data), opts)
	}
}

// benchmarkReaderDecode runs reader-based decode implementations over all corpora.
func benchmarkReaderDecode(b *testing.B, decode func([]byte, int, *Options)) {
	b.Helper()

	for _, corpus := range benchmarkCorpora {
		if !isPrimaryBenchmarkCorpus(corpus.name) {
			continue
		}

		opts := DefaultOptions()
		encoded, err := Compress(corpus.data, benchmarkEncodeOptions(corpus.name))
		if err != nil {
			b.Fatal(err)
		}

		b.Run(corpus.name+"/verify=true", func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(corpus.data)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				decode(encoded, len(corpus.data), opts)
			}
		})
	}
}

func BenchmarkChecksum(b *testing.B) {
	sizes := []int{15, 16, 64 << 10}
	for _, size := range sizes {
		data := make([]byte, size)
		if size == benchmarkCorpusSize {
			data = benchmarkCorpora[2].data
		} else {
			_, _ = rand.New(rand.NewSource(int64(size + 1))).Read(data)
		}

		implementations := []string{"pure", "production"}
		if size == 15 {
			implementations = []string{"production"}
		}

		for _, mode := range []string{"unsigned", "signed"} {
			for _, implementation := range implementations {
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
							benchmarkChecksumSink += sumSignedSSE2(data)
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

func BenchmarkDecompressOverlapBackref(b *testing.B) {
	opts := DefaultOptions()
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

// isPrimaryBenchmarkCorpus selects one workload for each distinct input profile.
func isPrimaryBenchmarkCorpus(name string) bool {
	return name == "text" || name == "repetitive" || name == "incompressible" || name == "long-distance"
}

// compressionRatio returns encoded size divided by raw size.
func compressionRatio(encoded, raw []byte) float64 {
	return float64(len(encoded)) / float64(len(raw))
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
