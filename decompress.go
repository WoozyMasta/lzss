// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/lzss

package lzss

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Decompress decompresses src into a new buffer of length outLen.
//
// Options nil means DefaultOptions (unsigned checksum, strict verification).
// Callers must validate untrusted output lengths before decoding.
func Decompress(src []byte, outLen int, opts *Options) ([]byte, error) {
	if len(src) < 4 {
		return nil, ErrInputTooShort
	}

	normalized, err := normalizeOptions(opts)
	if err != nil {
		return nil, err
	}

	out, consumed, err := decompressFromSlice(src, outLen, normalized)
	if err != nil {
		return nil, err
	}

	if consumed != len(src) {
		return nil, fmt.Errorf("%w: consumed=%d input=%d", ErrTrailingData, consumed, len(src))
	}

	return out, nil
}

// DecompressBlock decompresses one LZSS block from the beginning of src.
//
// It returns decompressed bytes and the number of consumed bytes (data + checksum).
// Unlike Decompress, this function ignores trailing bytes after the first block.
// Callers must validate untrusted output lengths before decoding.
func DecompressBlock(src []byte, outLen int, opts *Options) ([]byte, int, error) {
	if len(src) < 4 {
		return nil, 0, ErrInputTooShort
	}

	normalized, err := normalizeOptions(opts)
	if err != nil {
		return nil, 0, err
	}

	return decompressFromSlice(src, outLen, normalized)
}

// DecompressInto decodes one block into dst and returns the number of consumed source bytes.
//
// The destination length is the expected output length.
// Trailing bytes after the block are left unconsumed.
// The source and destination must not overlap.
func DecompressInto(dst, src []byte, opts *Options) (int, error) {
	if len(src) < 4 {
		return 0, ErrInputTooShort
	}

	normalized, err := normalizeOptions(opts)
	if err != nil {
		return 0, err
	}

	return decompressInto(dst, src, normalized)
}

// DecompressFromReader decompresses one LZSS block from r and returns consumed bytes.
//
// Decoding stops exactly after outLen output bytes and trailing 4-byte checksum are read.
// outLen controls the allocation size and must be validated by callers when untrusted.
// The count is bytes consumed from r, not bytes an underlying reader may have read ahead.
// Wrap ordinary readers in a buffered reader to control read-ahead.
func DecompressFromReader(r ByteReader, outLen int, opts *Options) ([]byte, int64, error) {
	countingReader, err := newCountingByteReader(r)
	if err != nil {
		return nil, 0, err
	}

	normalized, err := normalizeOptions(opts)
	if err != nil {
		return nil, 0, err
	}

	out, err := decompressFromByteReader(countingReader, outLen, normalized)
	if err != nil {
		return nil, countingReader.count, err
	}

	return out, countingReader.count, nil
}

// DecompressNFromReader decompresses N LZSS blocks from r with expected output lengths.
//
// It returns decompressed blocks and total consumed byte count across all blocks.
// Callers must validate individual and aggregate output sizes when lengths are untrusted.
// Wrap ordinary readers in a buffered reader to control read-ahead.
func DecompressNFromReader(r ByteReader, outLens []int, opts *Options) ([][]byte, int64, error) {
	countingReader, err := newCountingByteReader(r)
	if err != nil {
		return nil, 0, err
	}

	normalized, err := normalizeOptions(opts)
	if err != nil {
		return nil, 0, err
	}

	blocks := make([][]byte, 0, len(outLens))
	for i, outLen := range outLens {
		block, decodeErr := decompressFromByteReader(countingReader, outLen, normalized)
		if decodeErr != nil {
			return blocks, countingReader.count, fmt.Errorf("decode block %d: %w", i, decodeErr)
		}

		blocks = append(blocks, block)
	}

	return blocks, countingReader.count, nil
}

// DecompressUntilEOF decompresses blocks from r while nextOutLen returns (outLen, true).
//
// nextOutLen must provide expected unpacked size for each next block;
// false stops decoding without checking physical EOF. EOF before a requested block completes is an error.
// Returned blocks contain every successfully decoded block.
// Callers must validate individual and aggregate output sizes when lengths are untrusted.
// Wrap ordinary readers in a buffered reader to control read-ahead.
func DecompressUntilEOF(r ByteReader, nextOutLen func() (int, bool), opts *Options) ([][]byte, int64, error) {
	if nextOutLen == nil {
		return nil, 0, ErrNilOutLenProvider
	}

	countingReader, err := newCountingByteReader(r)
	if err != nil {
		return nil, 0, err
	}

	normalized, err := normalizeOptions(opts)
	if err != nil {
		return nil, 0, err
	}

	var blocks [][]byte

	for i := 0; ; i++ {
		outLen, ok := nextOutLen()
		if !ok {
			break
		}

		block, decodeErr := decompressFromByteReader(countingReader, outLen, normalized)
		if decodeErr != nil {
			return blocks, countingReader.count, fmt.Errorf("decode block %d: %w", i, decodeErr)
		}

		blocks = append(blocks, block)
	}

	return blocks, countingReader.count, nil
}

// newCountingByteReader tracks bytes consumed from an explicit byte reader.
func newCountingByteReader(r ByteReader) (*countingByteReader, error) {
	if r == nil {
		return nil, ErrNilReader
	}

	return &countingByteReader{base: r}, nil
}

// decompressFromByteReader decompresses from a byte reader.
func decompressFromByteReader(r *countingByteReader, outLen int, opts normalizedOptions) ([]byte, error) {
	if outLen < 0 {
		return nil, ErrNegativeOutLen
	}

	minMatch := opts.minMatchLength

	out := make([]byte, outLen)
	pos := 0

	// Read a byte from the reader.
	// If the reader returns an EOF error, return the error passed as eofErr.
	// Otherwise, return the error from the reader.
	readByte := func(eofErr error) (byte, error) {
		b, err := r.ReadByte()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return 0, eofErr
			}

			return 0, err
		}

		return b, nil
	}

	// Iterate over output bytes.
	for pos < outLen {
		flagByte, err := readByte(ErrUnexpectedEOF)
		if err != nil {
			return nil, err
		}

		if flagByte == 0xff && outLen-pos >= FlagBits {
			literals := out[pos : pos+FlagBits]
			if err := r.readFull(literals); err != nil {
				if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
					return nil, ErrUnexpectedEOFBit
				}

				return nil, err
			}

			pos += FlagBits

			continue
		}

		// Iterate over flag bytes for each output byte.
		for bit := range FlagBits {
			if pos >= outLen {
				break
			}

			// If bit is 1, it's a literal: 1 bit, 1 byte otherwise it's a pointer.
			if (flagByte>>bit)&1 == 1 {
				b, err := readByte(ErrUnexpectedEOFBit)
				if err != nil {
					return nil, err
				}

				out[pos] = b
				pos++
			} else {
				lo, err := readByte(ErrUnexpectedEOFBit)
				if err != nil {
					return nil, err
				}

				hi, err := readByte(ErrUnexpectedEOFBit)
				if err != nil {
					return nil, err
				}

				// Pointer: LE 16-bit = [offset_lo8, (offset_hi4<<4)|(length-minMatch)]; offset is backward from pos.
				pointer := uint16(lo) | (uint16(hi) << 8)
				low8 := int(pointer & 0xFF)
				hi4 := int((pointer & 0xF000) >> 12)
				offset := low8 + (hi4 << 8)
				length := int((pointer&0x0F00)>>8) + minMatch

				if offset == 0 {
					need := min(length, outLen-pos)
					clear(out[pos : pos+need])

					pos += need

					continue
				}

				rpos := pos - offset // source start in output buffer
				need := length       // bytes to copy (may be capped by outLen later)

				// Offset can refer before start of output: fill with Filler (0x20) for those bytes.
				if rpos < 0 {
					fillCount := min(-rpos, need)
					fillCount = min(fillCount, outLen-pos)
					endFill := pos + fillCount

					for j := pos; j < endFill; j++ {
						out[j] = Filler
					}

					pos += fillCount
					need -= fillCount
					rpos = 0
				}

				// Copy bytes from source to output.
				if need > 0 && pos < outLen {
					if need > outLen-pos {
						need = outLen - pos
					}

					// Overlapping back-ref (offset < need): must copy byte-by-byte so each written byte
					// is visible to the next read (RLE-like). copy(dst, src) does not handle overlap.
					if offset < need {
						copyOverlappingBackref(out[pos:pos+need], out[rpos:pos])
					} else {
						srcSpan := out[rpos : rpos+need]
						copy(out[pos:pos+need], srcSpan)
					}

					pos += need
				}
			}

			if pos >= outLen {
				break
			}
		}

		if pos >= outLen {
			break
		}
	}

	var checksumBytes [4]byte

	for i := range 4 {
		b, err := readByte(ErrInputTooShort)
		if err != nil {
			return nil, err
		}

		checksumBytes[i] = b
	}

	readCrc := binary.LittleEndian.Uint32(checksumBytes[:])

	if opts.verifyChecksum {
		if opts.checksum == ChecksumSigned {
			calcCrc := sumSigned(out)
			// #nosec G115 // intentional: compare stored uint32 as int32 for signed checksum
			if calcCrc != int32(readCrc) {
				return nil, fmt.Errorf("checksum mismatch (signed): got=0x%x expected=0x%x", uint32(calcCrc), readCrc)
			}
		} else {
			// #nosec G115 // compare unsigned checksum using its two's-complement bit pattern.
			calcCrc := uint32(sumUnsigned(out))
			// #nosec G115 // intentional: compare int32 sum as uint32 for unsigned checksum
			if calcCrc != readCrc {
				return nil, fmt.Errorf("checksum mismatch (unsigned): got=0x%x expected=0x%x", calcCrc, readCrc)
			}
		}
	}

	return out, nil
}

// decompressFromSlice decompresses one LZSS block from in-memory bytes and reports consumed input bytes.
func decompressFromSlice(src []byte, outLen int, opts normalizedOptions) ([]byte, int, error) {
	if outLen < 0 {
		return nil, 0, ErrNegativeOutLen
	}

	if outLen > maxPossibleDecodedSize(len(src)-4, opts.minMatchLength) {
		consumed, reachable, err := scanSliceToOutput(src, outLen, opts.minMatchLength)
		if !reachable {
			return nil, consumed, err
		}
	}

	out := make([]byte, outLen)

	consumed, err := decompressInto(out, src, opts)
	if err != nil {
		return nil, consumed, err
	}

	return out, consumed, nil
}

// maxPossibleDecodedSize returns a conservative output bound for a payload.
func maxPossibleDecodedSize(payloadLen, minMatch int) int {
	// The caller excludes the trailer; treating each payload pair as a pointer is conservative.
	maxMatch := MaxMatch
	if minMatch == MinMatch2 {
		maxMatch--
	}

	pairs := payloadLen / 2
	if pairs > int(^uint(0)>>1)/maxMatch {
		return int(^uint(0) >> 1)
	}

	bound := pairs * maxMatch

	if payloadLen%2 != 0 {
		if bound > int(^uint(0)>>1)-maxMatch {
			return int(^uint(0) >> 1)
		}

		bound += maxMatch
	}

	return bound
}

// scanSliceToOutput checks malformed input without allocating the requested output.
func scanSliceToOutput(
	src []byte,
	outLen int,
	minMatch int,
) (int, bool, error) {
	inPos := 0
	remaining := outLen

	for remaining > 0 {
		if inPos >= len(src) {
			return inPos, false, ErrUnexpectedEOF
		}

		flagByte := src[inPos]
		inPos++

		if flagByte == 0xff && remaining >= FlagBits {
			if len(src)-inPos < FlagBits {
				return inPos, false, ErrUnexpectedEOFBit
			}

			inPos += FlagBits
			remaining -= FlagBits

			continue
		}

		for bit := range FlagBits {
			if remaining == 0 {
				break
			}

			if (flagByte>>bit)&1 == 1 {
				if inPos >= len(src) {
					return inPos, false, ErrUnexpectedEOFBit
				}

				inPos++
				remaining--

				continue
			}

			if len(src)-inPos < 2 {
				return inPos, false, ErrUnexpectedEOFBit
			}

			length := int(src[inPos+1]&0x0f) + minMatch
			inPos += 2
			remaining -= min(length, remaining)
		}
	}

	return inPos, true, nil
}

// decompressInto decodes one block into dst using already validated options.
func decompressInto(dst, src []byte, opts normalizedOptions) (int, error) {
	consumed, storedChecksum, err := decompressFromSliceCore(dst, src, opts.minMatchLength, opts.verifyChecksum)
	if err != nil {
		return consumed, err
	}

	if !opts.verifyChecksum {
		return consumed, nil
	}

	if opts.checksum == ChecksumSigned {
		calcChecksum := sumSigned(dst)
		// #nosec G115 // stored checksum is the signed sum's two's-complement bit pattern.
		if calcChecksum != int32(storedChecksum) {
			return consumed, fmt.Errorf(
				"checksum mismatch (signed): got=0x%x expected=0x%x",
				uint32(calcChecksum), storedChecksum,
			)
		}
	} else {
		// #nosec G115 // compare the unsigned sum's two's-complement bit pattern.
		calcChecksum := uint32(sumUnsigned(dst))
		if calcChecksum != storedChecksum {
			return consumed, fmt.Errorf(
				"checksum mismatch (unsigned): got=0x%x expected=0x%x",
				calcChecksum, storedChecksum,
			)
		}
	}

	return consumed, nil
}

// decompressFromSliceCore decodes one block without checksum arithmetic and
// returns the stored checksum and consumed-byte count.
func decompressFromSliceCore(out, src []byte, minMatch int, verifyChecksum bool) (int, uint32, error) {
	outLen := len(out)
	inPos := 0
	pos := 0

	for pos < outLen {
		if inPos >= len(src) {
			return inPos, 0, ErrUnexpectedEOF
		}

		flagByte := src[inPos]
		inPos++

		if flagByte == 0xff && outLen-pos >= FlagBits {
			if len(src)-inPos < FlagBits {
				return inPos, 0, ErrUnexpectedEOFBit
			}

			literals := src[inPos : inPos+FlagBits]
			copy(out[pos:pos+FlagBits], literals)

			inPos += FlagBits
			pos += FlagBits

			continue
		}

		for bit := range FlagBits {
			if pos >= outLen {
				break
			}

			if (flagByte>>bit)&1 == 1 {
				if inPos >= len(src) {
					return inPos, 0, ErrUnexpectedEOFBit
				}

				out[pos] = src[inPos]
				inPos++
				pos++

				continue
			}

			if len(src)-inPos < 2 {
				return inPos, 0, ErrUnexpectedEOFBit
			}

			lo := int(src[inPos])
			hi := int(src[inPos+1])
			inPos += 2

			// Pointer byte layout: [offset_lo8, (offset_hi4<<4)|(length-minMatch)].
			offset := lo + ((hi & 0xF0) << 4)
			length := (hi & 0x0F) + minMatch

			if offset == 0 {
				need := min(length, outLen-pos)
				clear(out[pos : pos+need])

				pos += need

				continue
			}

			rpos := pos - offset // source start in output buffer
			need := length       // bytes to copy (may be capped by outLen later)

			// Offset can refer before start of output: fill with Filler (0x20) for those bytes.
			if rpos < 0 {
				fillCount := min(-rpos, need)
				fillCount = min(fillCount, outLen-pos)
				endFill := pos + fillCount

				for j := pos; j < endFill; j++ {
					out[j] = Filler
				}

				pos += fillCount
				need -= fillCount
				rpos = 0
			}

			// Copy bytes from source to output.
			if need > 0 && pos < outLen {
				if need > outLen-pos {
					need = outLen - pos
				}

				// Overlapping back-ref (offset < need): must copy byte-by-byte so each written byte
				// is visible to the next read (RLE-like). copy(dst, src) does not handle overlap.
				if offset < need {
					copyOverlappingBackref(out[pos:pos+need], out[rpos:pos])
				} else {
					srcSpan := out[rpos : rpos+need]
					copy(out[pos:pos+need], srcSpan)
				}

				pos += need
			}
		}
	}

	var checksumBytes [4]byte

	if verifyChecksum {
		// Strict mode historically consumed available checksum bytes before reporting truncation.
		for i := range checksumBytes {
			if inPos >= len(src) {
				return inPos, 0, ErrInputTooShort
			}

			checksumBytes[i] = src[inPos]
			inPos++
		}
	} else {
		// Lenient mode checks the full trailer before consuming any bytes.
		if len(src)-inPos < len(checksumBytes) {
			return inPos, 0, ErrInputTooShort
		}

		copy(checksumBytes[:], src[inPos:inPos+len(checksumBytes)])

		inPos += len(checksumBytes)
	}

	return inPos, binary.LittleEndian.Uint32(checksumBytes[:]), nil
}

// copyOverlappingBackref expands dst using the initial bytes in src as an LZ pattern.
func copyOverlappingBackref(dst, src []byte) {
	copied := copy(dst, src)
	for copied < len(dst) {
		copied += copy(dst[copied:], dst[:copied])
	}
}
