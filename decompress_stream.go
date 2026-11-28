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

const (
	// streamWriteBufferSize is the chunk size used before flushing decoded bytes to writer.
	streamWriteBufferSize = 32 * 1024
)

// DecompressToWriter decompresses one LZSS block from src into dst without allocating full output.
//
// It returns consumed compressed byte count (including trailing checksum).
// Output may be written before checksum verification; use it only after nil error.
// Callers needing atomic output must stage it themselves.
// Wrap ordinary readers in a buffered reader to control read-ahead.
func DecompressToWriter(dst io.Writer, src ByteReader, outLen int, opts *Options) (int64, error) {
	if dst == nil {
		return 0, ErrNilWriter
	}

	countingReader, err := newCountingByteReader(src)
	if err != nil {
		return 0, err
	}

	normalized, err := normalizeOptions(opts)
	if err != nil {
		return 0, err
	}

	err = decompressToWriterFromByteReader(dst, countingReader, outLen, normalized)
	if err != nil {
		return countingReader.count, err
	}

	return countingReader.count, nil
}

// decompressToWriterFromByteReader decompresses one LZSS block into writer from counted source.
func decompressToWriterFromByteReader(dst io.Writer, r *countingByteReader, outLen int, opts normalizedOptions) error {
	if outLen < 0 {
		return ErrNegativeOutLen
	}

	minMatch := opts.minMatchLength

	signed := opts.checksum == ChecksumSigned

	var calcCrc int32

	produced := 0
	outputBuf := make([]byte, 0, min(outLen, WindowSize+streamWriteBufferSize+MaxMatch))

	flush := func(n int) error {
		if n == 0 {
			return nil
		}

		chunk := outputBuf[:n]

		if opts.verifyChecksum {
			if signed {
				calcCrc += sumSigned(chunk)
			} else {
				calcCrc += sumUnsigned(chunk)
			}
		}

		return writeFullOnce(dst, chunk)
	}

	flushReady := func() error {
		if len(outputBuf) < WindowSize+streamWriteBufferSize {
			return nil
		}

		flushLen := len(outputBuf) - WindowSize
		if err := flush(flushLen); err != nil {
			return err
		}

		copy(outputBuf, outputBuf[flushLen:])

		outputBuf = outputBuf[:WindowSize]

		return nil
	}

	emitByte := func(b byte) error {
		outputBuf = append(outputBuf, b)
		produced++

		return flushReady()
	}

	emitSpan := func(data []byte) error {
		outputBuf = append(outputBuf, data...)
		produced += len(data)

		return flushReady()
	}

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

	for produced < outLen {
		flagByte, err := readByte(ErrUnexpectedEOF)
		if err != nil {
			return err
		}

		if flagByte == 0xff && outLen-produced >= FlagBits {
			literals := r.scratch[:FlagBits]
			if err := r.readFull(literals); err != nil {
				if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
					return ErrUnexpectedEOFBit
				}

				return err
			}

			if err := emitSpan(literals); err != nil {
				return err
			}

			continue
		}

		for bit := range FlagBits {
			if produced >= outLen {
				break
			}

			if (flagByte>>bit)&1 == 1 {
				b, err := readByte(ErrUnexpectedEOFBit)
				if err != nil {
					return err
				}

				if err := emitByte(b); err != nil {
					return err
				}

				continue
			}

			lo, err := readByte(ErrUnexpectedEOFBit)
			if err != nil {
				return err
			}

			hi, err := readByte(ErrUnexpectedEOFBit)
			if err != nil {
				return err
			}

			pointer := uint16(lo) | (uint16(hi) << 8)
			offset := int(pointer&0x00FF) + (int(pointer&0xF000) >> 4)
			length := int((pointer&0x0F00)>>8) + minMatch

			need := min(length, outLen-produced)
			if offset == 0 {
				match := r.scratch[:need]
				clear(match)

				if err := emitSpan(match); err != nil {
					return err
				}

				continue
			}

			fillerLen := min(max(offset-produced, 0), need)

			for i := range fillerLen {
				r.scratch[i] = Filler
			}

			if fillerLen > 0 {
				if err := emitSpan(r.scratch[:fillerLen]); err != nil {
					return err
				}

				need -= fillerLen
			}

			if need == 0 {
				continue
			}

			if offset >= need {
				start := len(outputBuf)
				outputBuf = outputBuf[:start+need]
				copy(outputBuf[start:], outputBuf[start-offset:start-offset+need])

				produced += need

				if err := flushReady(); err != nil {
					return err
				}

				continue
			}

			start := len(outputBuf)
			outputBuf = outputBuf[:start+need]
			copyOverlappingBackref(outputBuf[start:], outputBuf[start-offset:start])

			produced += need

			if err := flushReady(); err != nil {
				return err
			}
		}
	}

	var checksumBytes [4]byte

	for i := range 4 {
		b, err := readByte(ErrInputTooShort)
		if err != nil {
			return err
		}

		checksumBytes[i] = b
	}

	if err := flush(len(outputBuf)); err != nil {
		return err
	}

	if !opts.verifyChecksum {
		return nil
	}

	readCrc := binary.LittleEndian.Uint32(checksumBytes[:])
	if signed {
		// #nosec G115 // compare stored uint32 as int32 for signed checksum.
		if calcCrc != int32(readCrc) {
			return fmt.Errorf("checksum mismatch (signed): got=0x%x expected=0x%x", uint32(calcCrc), readCrc)
		}

		return nil
	}

	if opts.verifyChecksum {
		// #nosec G115 // compare unsigned checksum using its two's-complement bit pattern.
		unsignedChecksum := uint32(calcCrc)
		if unsignedChecksum != readCrc {
			return fmt.Errorf("checksum mismatch (unsigned): got=0x%x expected=0x%x", unsignedChecksum, readCrc)
		}
	}

	return nil
}
