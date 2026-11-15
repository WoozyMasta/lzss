// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/lzss

package lzss_test

import (
	"bytes"
	"fmt"

	"github.com/woozymasta/lzss"
)

// ExampleCompress demonstrates a compression and decompression round trip.
func ExampleCompress() {
	input := []byte("hello, LZSS")

	encoded, err := lzss.Compress(input, nil)
	if err != nil {
		panic(err)
	}

	decoded, err := lzss.Decompress(encoded, len(input), nil)
	if err != nil {
		panic(err)
	}

	fmt.Println(string(decoded))

	// Output: hello, LZSS
}

// ExampleDecompressFromReader demonstrates decoding one block from a reader.
func ExampleDecompressFromReader() {
	input := []byte("one block")

	encoded, err := lzss.Compress(input, nil)
	if err != nil {
		panic(err)
	}

	decoded, consumed, err := lzss.DecompressFromReader(bytes.NewReader(encoded), len(input), nil)
	if err != nil {
		panic(err)
	}

	fmt.Println(string(decoded), consumed == int64(len(encoded)))

	// Output: one block true
}

// ExampleDecompressNFromReader demonstrates decoding multiple blocks from a reader.
func ExampleDecompressNFromReader() {
	first := []byte("first")
	second := []byte("second")

	encodedFirst, err := lzss.Compress(first, nil)
	if err != nil {
		panic(err)
	}

	encodedSecond, err := lzss.Compress(second, nil)
	if err != nil {
		panic(err)
	}

	stream := bytes.NewReader(append(encodedFirst, encodedSecond...))

	blocks, consumed, err := lzss.DecompressNFromReader(stream, []int{len(first), len(second)}, nil)
	if err != nil {
		panic(err)
	}

	fmt.Println(string(blocks[0]), string(blocks[1]), consumed == int64(len(encodedFirst)+len(encodedSecond)))

	// Output: first second true
}

// ExampleDecompressToWriter demonstrates streaming decompression into a writer.
func ExampleDecompressToWriter() {
	input := []byte("streaming decode")

	encoded, err := lzss.Compress(input, nil)
	if err != nil {
		panic(err)
	}

	var decoded bytes.Buffer

	consumed, err := lzss.DecompressToWriter(&decoded, bytes.NewReader(encoded), len(input), nil)
	if err != nil {
		panic(err)
	}

	// Use decoded output only after checksum verification succeeds.
	fmt.Println(decoded.String(), consumed == int64(len(encoded)))

	// Output: streaming decode true
}

// ExampleSignedLenientOptions demonstrates decoding signed checksums in lenient mode.
func ExampleSignedLenientOptions() {
	input := []byte("signed checksum")

	encoded, err := lzss.Compress(input, &lzss.CompressOptions{Checksum: lzss.ChecksumSigned})
	if err != nil {
		panic(err)
	}

	encoded[len(encoded)-1] ^= 0xff

	decoded, err := lzss.Decompress(encoded, len(input), lzss.SignedLenientOptions())
	if err != nil {
		panic(err)
	}

	fmt.Println(string(decoded))

	// Output: signed checksum
}

// ExampleMinMatch2 demonstrates round-trip encoding with two-byte matches.
func ExampleMinMatch2() {
	input := []byte("xyxyxyxy")
	compressOptions := lzss.DefaultCompressOptions()
	compressOptions.MinMatchLength = lzss.MinMatch2

	encoded, err := lzss.Compress(input, compressOptions)
	if err != nil {
		panic(err)
	}

	decodeOptions := lzss.DefaultOptions()
	decodeOptions.MinMatchLength = lzss.MinMatch2

	decoded, err := lzss.Decompress(encoded, len(input), decodeOptions)
	if err != nil {
		panic(err)
	}

	fmt.Println(string(decoded))

	// Output: xyxyxyxy
}

// ExampleCompressToWriter demonstrates streaming compression and decompression.
func ExampleCompressToWriter() {
	input := []byte("streaming compression")

	var encoded bytes.Buffer

	inSize, outSize, err := lzss.CompressToWriter(&encoded, bytes.NewReader(input), nil)
	if err != nil {
		panic(err)
	}

	var decoded bytes.Buffer

	_, err = lzss.DecompressToWriter(&decoded, bytes.NewReader(encoded.Bytes()), len(input), nil)
	if err != nil {
		panic(err)
	}

	fmt.Println(inSize == int64(len(input)), outSize == int64(encoded.Len()), decoded.String())

	// Output: true true streaming compression
}
