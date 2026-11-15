// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/lzss

package lzss

import (
	"encoding/binary"
	"math"
	"math/bits"
)

const (
	// matchHashBits is the number of bits used to index match hash buckets.
	matchHashBits = 12
	// matchHashSize is the number of buckets in the match hash table.
	matchHashSize = 1 << matchHashBits
	// sliceMatchHashBits gives the slice matcher a larger table for random-access input.
	sliceMatchHashBits = 13
	// sliceMatchHashSize is the number of slice matcher hash buckets.
	sliceMatchHashSize = 1 << sliceMatchHashBits
)

// matchFinder indexes previous source positions by short-prefix hash.
type matchFinder struct {
	head  [sliceMatchHashSize]int32
	chain [WindowSize]int32
}

// CompressOptions configures compression. A nil pointer uses
// DefaultCompressOptions; a zero value emits literals without match searches.
type CompressOptions struct {
	// Checksum mode: unsigned or signed.
	Checksum ChecksumMode
	// SearchLimit is the maximum backward distance searched for matches.
	// Values at or below zero emit literals only; values above MaxOffset are clamped.
	SearchLimit int
	// MinMatchLength: 3 (default) encodes length 3..18; 2 encodes 2..17. Zero is 3.
	MinMatchLength int
}

// DefaultCompressOptions returns unsigned-checksum options with SearchLimit 2048.
func DefaultCompressOptions() *CompressOptions {
	return &CompressOptions{
		Checksum:    ChecksumUnsigned,
		SearchLimit: 2048,
	}
}

// Compress compresses src. Options nil means DefaultCompressOptions().
func Compress(src []byte, opts *CompressOptions) ([]byte, error) {
	return AppendCompress(nil, src, opts)
}

// AppendCompress appends the compressed src to dst.
// Options nil means DefaultCompressOptions().
// The src bytes must not overlap dst's backing array.
// On validation errors, dst is returned unchanged.
func AppendCompress(dst, src []byte, opts *CompressOptions) ([]byte, error) {
	normalized, err := normalizeCompressOptions(opts)
	if err != nil {
		return dst, err
	}

	if len(src) == 0 {
		return dst, ErrEmptyInput
	}

	limit := normalized.searchLimit
	if limit > 0 && matchFinderInputTooLarge(len(src)) {
		return dst, ErrInputTooLarge
	}

	signed := normalized.checksum == ChecksumSigned

	var crc int32

	if signed {
		crc = sumSigned(src)
	} else {
		crc = sumUnsigned(src)
	}

	// Pre-allocate: worst case is all literals + flag bytes + 4 crc; slight overestimate.
	bufCap := len(src) + (len(src)+7)/8 + 4 + 64
	if cap(dst)-len(dst) < bufCap {
		grown := make([]byte, len(dst), len(dst)+bufCap)
		copy(grown, dst)

		dst = grown
	}

	out := dst

	var flagByte byte

	bitCount := 0
	flagPos := -1

	writeFlags := func() {
		if flagPos >= 0 {
			out[flagPos] = flagByte
		}

		flagByte = 0
		bitCount = 0
	}
	startChunk := func() {
		flagPos = len(out)
		out = append(out, 0)
	}

	startChunk()

	minMatch := normalized.minMatchLength

	// If search limit is 0, we don't need to search for matches.
	if limit <= 0 {
		// Fast path for literals only (no match search window needed).
		for i := range src {
			flagByte |= 1 << bitCount

			out = append(out, src[i])

			bitCount++
			if bitCount == FlagBits {
				writeFlags()

				if i+1 < len(src) {
					startChunk()
				}
			}
		}

		if bitCount > 0 {
			writeFlags()
		}

		buf := make([]byte, 4)
		binary.LittleEndian.PutUint32(buf, uint32(crc)) // #nosec G115 // store checksum bit pattern

		out = append(out, buf...)

		return out, nil
	}

	finder := new(matchFinder)
	i := 0

	for i < len(src) {
		bestLen, bestOff := finder.find(src, i, limit, minMatch)

		if bestLen >= minMatch {
			// Encode back-reference: LE 16-bit = [offset_lo8, (offset_hi4<<4)|(length-minMatch)];
			// length minMatch..minMatch+15.
			offset := bestOff
			length := bestLen
			maxEncLen := minMatch + 15

			if length > maxEncLen {
				length = maxEncLen
			}

			low := offset & 0xFF
			hi4 := (offset & 0x0F00) << 4
			pLen := (length - minMatch) << 8
			pointer := uint16(hi4 | low | pLen) // #nosec G115
			out = append(out, byte(pointer&0xFF), byte(pointer>>8))

			finder.insertRange(src, i, length, minMatch)

			i += length
		} else {
			flagByte |= 1 << bitCount

			out = append(out, src[i])
			finder.insert(src, i, minMatch)

			i++
		}

		bitCount++
		if bitCount == FlagBits {
			writeFlags()

			if i < len(src) {
				startChunk()
			}
		}
	}

	if bitCount > 0 {
		writeFlags()
	}

	buf := make([]byte, 4)
	binary.LittleEndian.PutUint32(buf, uint32(crc)) // #nosec G115 // store checksum bit pattern

	out = append(out, buf...)

	return out, nil
}

// find returns the longest indexed match and its backward offset for pos.
func (finder *matchFinder) find(src []byte, pos, limit, minMatch int) (int, int) {
	maxLen := min(minMatch+15, len(src)-pos)
	if maxLen < minMatch {
		return 0, 0
	}

	hash := matchHash(src, pos, minMatch)
	candidate := int(finder.head[hash]) - 1
	bestLen := 0
	bestOff := 0

	for candidate >= 0 {
		offset := pos - candidate
		if offset > limit {
			break
		}

		candidateMaxLen := maxLen
		if candidateMaxLen <= bestLen {
			candidate = int(finder.chain[candidate&windowMask]) - 1

			continue
		}

		if bestLen == 0 || src[candidate+bestLen] == src[pos+bestLen] {
			length := matchLength(src[candidate:], src[pos:], candidateMaxLen)
			if length > bestLen {
				bestLen = length
				bestOff = offset

				if bestLen == maxLen {
					break
				}
			}
		}

		candidate = int(finder.chain[candidate&windowMask]) - 1
	}

	return bestLen, bestOff
}

// insertRange indexes consecutive source positions consumed by one token.
func (finder *matchFinder) insertRange(src []byte, pos, length, minMatch int) {
	for end := pos + length; pos < end; pos++ {
		finder.insert(src, pos, minMatch)
	}
}

// insert indexes one source position and computes its hash.
func (finder *matchFinder) insert(src []byte, pos, minMatch int) {
	if len(src)-pos < minMatch {
		return
	}

	hash := matchHash(src, pos, minMatch)
	finder.chain[pos&windowMask] = finder.head[hash]
	finder.head[hash] = int32(pos + 1) // #nosec G115 // source length is checked before match finding
}

// matchHash returns the hash bucket for the minimum match prefix at pos.
func matchHash(src []byte, pos, minMatch int) int {
	prefix := src[pos:]
	hash := uint32(prefix[0]) | uint32(prefix[1])<<8

	if minMatch > MinMatch2 {
		hash |= uint32(prefix[2]) << 16
	}

	hash *= 0x1e35a7bd

	return int(hash >> (32 - sliceMatchHashBits))
}

// matchHashPrefix returns a hash bucket for a minimum match prefix.
func matchHashPrefix(prefix []byte, minMatch int) int {
	hash := uint32(prefix[0]) | uint32(prefix[1])<<8
	if minMatch > MinMatch2 {
		hash |= uint32(prefix[2]) << 16
	}

	hash *= 0x1e35a7bd

	return int(hash >> (32 - matchHashBits))
}

// matchLength returns the common prefix length capped at maxLen.
func matchLength(left, right []byte, maxLen int) int {
	length := 0

	if maxLen >= 8 {
		difference := binary.LittleEndian.Uint64(left[:8]) ^ binary.LittleEndian.Uint64(right[:8])
		if difference != 0 {
			return bits.TrailingZeros64(difference) / 8
		}

		length = 8
	} else {
		for length < maxLen && left[length] == right[length] {
			length++
		}

		return length
	}

	for length+8 <= maxLen {
		difference := binary.LittleEndian.Uint64(
			left[length:length+8],
		) ^ binary.LittleEndian.Uint64(
			right[length:length+8],
		)
		if difference != 0 {
			return length + bits.TrailingZeros64(difference)/8
		}

		length += 8
	}

	for length < maxLen && left[length] == right[length] {
		length++
	}

	return length
}

// matchFinderInputTooLarge reports whether absolute int32 positions would overflow.
func matchFinderInputTooLarge(size int) bool {
	return int64(size) > math.MaxInt32
}
