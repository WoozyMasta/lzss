// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/lzss

package lzss

import (
	"errors"
	"io"
)

// ByteReader is the input contract for block decoders.
//
// Decoders count bytes read from this value;
// an underlying source wrapped by it may have read ahead.
// Pass a buffered reader to control that read-ahead.
type ByteReader interface {
	io.Reader
	io.ByteReader
}

// countingByteReader counts bytes consumed from a stream source.
type countingByteReader struct {
	base    ByteReader     // Source whose buffering is owned by the caller.
	count   int64          // Number of bytes consumed by the decoder.
	scratch [MaxMatch]byte // Temporary storage for decoded matches.
}

// Read reads p and increments the consumed-byte count.
func (r *countingByteReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}

	n, err := r.base.Read(p)
	r.count += int64(n)

	return n, err
}

// ReadByte reads one byte and increments the consumed-byte count.
func (r *countingByteReader) ReadByte() (byte, error) {
	b, err := r.base.ReadByte()
	if err != nil {
		return 0, err
	}

	r.count++

	return b, nil
}

// readFull reads exactly len(p) bytes without reading past p.
func (r *countingByteReader) readFull(p []byte) error {
	for len(p) > 0 {
		n, err := r.Read(p)
		p = p[n:]

		if len(p) == 0 {
			return nil
		}

		if err != nil {
			if errors.Is(err, io.EOF) && len(p) > 0 {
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
