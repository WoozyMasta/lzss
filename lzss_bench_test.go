// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/lzss

package lzss

import (
	"bytes"
	"math/rand"
)

// benchmarkCorpusSize is the input size used by compression benchmarks.
const benchmarkCorpusSize = 64 * 1024

// benchmarkCorpora provides compact inputs shared by contract tests.
var benchmarkCorpora = newBenchmarkCorpora()

// benchmarkCorpus names a deterministic codec test input.
type benchmarkCorpus struct {
	name string
	data []byte
}

// newBenchmarkCorpora builds inputs for correctness coverage, not the perf gate.
func newBenchmarkCorpora() []benchmarkCorpus {
	incompressible := make([]byte, benchmarkCorpusSize)
	// #nosec G404 // fixed seed keeps benchmark data reproducible.
	_, _ = rand.New(rand.NewSource(1)).Read(incompressible)

	longDistance := make([]byte, 0, benchmarkCorpusSize)
	for len(longDistance) < benchmarkCorpusSize {
		block := make([]byte, 3072)
		// #nosec G404 // fixed seeds keep benchmark data reproducible.
		_, _ = rand.New(rand.NewSource(int64(len(longDistance) + 1))).Read(block)
		longDistance = append(longDistance, block...)
		longDistance = append(longDistance, block...)
	}

	return []benchmarkCorpus{
		{
			name: "text",
			data: bytes.Repeat(
				[]byte("Lorem ipsum dolor sit amet, consectetur adipiscing elit. "),
				1150,
			)[:benchmarkCorpusSize],
		},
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

// newHashAdversarialCorpus creates colliding two-byte prefixes with varied high nibbles.
func newHashAdversarialCorpus(length int) []byte {
	data := make([]byte, length)
	values := rand.New(rand.NewSource(17)) // #nosec G404 // fixed seed keeps benchmark data reproducible.

	for index := 0; index+1 < len(data); index += 2 {
		data[index] = byte((values.Intn(16) << 4) & 0xff)
		data[index+1] = 0x55
	}

	return data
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

	return raw, appendChecksum(payload, raw)
}
