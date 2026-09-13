// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Maxim Levchenko (WoozyMasta)
// Source: github.com/woozymasta/lzss

package lzss

import "io"

// countingByteReaderBufferSize bounds read-ahead for readers without ReadByte.
const countingByteReaderBufferSize = 4096

// countingByteReader counts bytes consumed from a stream source.
type countingByteReader struct {
	base       io.ByteReader  // Direct byte-reading path when the source provides ReadByte.
	baseReader io.Reader      // Source used for buffered reads and exact span reads.
	inputErr   error          // Terminal error deferred until buffered bytes are consumed.
	input      []byte         // Buffered input used when the source has no ReadByte method.
	count      int64          // The number of bytes read.
	inputPos   int            // Next unread byte in input.
	inputLen   int            // Number of valid bytes in input.
	scratch    [MaxMatch]byte // Temporary storage for decoded matches.
}

// Read reads p from the reader and increments the count.
func (r *countingByteReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}

	if r.base == nil {
		if r.inputPos < r.inputLen {
			n := copy(p, r.input[r.inputPos:r.inputLen])
			r.inputPos += n
			r.count += int64(n)

			return n, nil
		}
		if r.inputErr != nil {
			return 0, r.inputErr
		}
	}

	n, err := r.baseReader.Read(p)
	r.count += int64(n)
	if r.base == nil && n > 0 && err != nil {
		r.inputErr = err
		// Deliver the buffered bytes before exposing the terminal read error.
		err = nil
	}

	return n, err
}

// readFull reads exactly len(p) bytes without reading past p.
func (r *countingByteReader) readFull(p []byte) error {
	for len(p) > 0 {
		n, err := r.Read(p)
		p = p[n:]
		if err != nil {
			if err == io.EOF && len(p) > 0 {
				return io.ErrUnexpectedEOF
			}
			return err
		}

		if n == 0 {
			return io.ErrNoProgress
		}
	}

	return nil
}

// ReadByte reads a byte from the reader and increments the count.
func (r *countingByteReader) ReadByte() (byte, error) {
	if r.base != nil {
		b, err := r.base.ReadByte()
		if err != nil {
			return 0, err
		}

		r.count++

		return b, nil
	}

	if r.inputPos == r.inputLen {
		if r.inputErr != nil {
			return 0, r.inputErr
		}

		for emptyReads := 0; ; emptyReads++ {
			n, err := r.baseReader.Read(r.input)
			if n > 0 {
				r.inputPos = 0
				r.inputLen = n
				r.inputErr = err
				break
			}

			if err != nil {
				r.inputErr = err
				return 0, err
			}
			if emptyReads == 99 {
				return 0, io.ErrNoProgress
			}
		}
	}

	b := r.input[r.inputPos]
	r.inputPos++
	r.count++

	return b, nil
}
