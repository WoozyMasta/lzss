// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/lzss

package lzss

import (
	"encoding/binary"
	"errors"
	"io"
)

const (
	// compressReadBufferSize is internal source read chunk size for stream compressor.
	compressReadBufferSize = 4 * 1024
)

// countingWriter writes to base writer and tracks written byte count.
type countingWriter struct {
	base  io.Writer
	count int64
}

// compressByteSource reads bytes from io.Reader via internal chunk buffer.
type compressByteSource struct {
	base       io.Reader
	pendingErr error
	buf        []byte
	pos        int
	n          int
	count      int64 // Number of bytes returned by the source reader.
	checksum   int32 // Checksum of bytes read into the current stream.
	signed     bool  // Whether bytes use signed checksum interpretation.
}

// streamMatchFinder indexes bounded stream history by short-prefix hash.
type streamMatchFinder struct {
	head  [matchHashSize]int64
	chain [WindowSize]int64
}

// Write writes p to base writer and increments the byte counter.
func (writer *countingWriter) Write(p []byte) (int, error) {
	n, err := writer.base.Write(p)
	writer.count += int64(n)

	if err == nil && n < len(p) {
		err = io.ErrShortWrite
	}

	return n, err
}

// read copies one buffered source span into p.
func (source *compressByteSource) read(p []byte) (int, error) {
	if err := source.refill(); err != nil {
		return 0, err
	}

	n := copy(p, source.buf[source.pos:source.n])
	source.pos += n

	return n, nil
}

// readByte reads one buffered source byte.
func (source *compressByteSource) readByte() (byte, error) {
	if err := source.refill(); err != nil {
		return 0, err
	}

	b := source.buf[source.pos]
	source.pos++

	return b, nil
}

// refill reads the next source chunk when the internal buffer is empty.
func (source *compressByteSource) refill() error {
	if source.pos < source.n {
		return nil
	}

	if source.pendingErr != nil {
		err := source.pendingErr
		if !errors.Is(err, io.EOF) {
			source.pendingErr = nil
		}

		if errors.Is(err, io.EOF) {
			return io.EOF
		}

		return err
	}

	n, err := source.base.Read(source.buf)
	source.count += int64(n)

	if n > 0 {
		source.pos = 0
		source.n = n
		source.pendingErr = err

		if source.signed {
			source.checksum += sumSigned(source.buf[:n])
		} else {
			source.checksum += sumUnsigned(source.buf[:n])
		}

		return nil
	}

	if err != nil {
		if errors.Is(err, io.EOF) {
			source.pendingErr = io.EOF

			return io.EOF
		}

		return err
	}

	return io.ErrNoProgress
}

// CompressToWriter compresses one stream from src into dst using bounded memory.
//
// It returns the number of bytes read from src and the number of bytes accepted by dst.
// The written count includes the checksum trailer.
// On error, src may have been read ahead beyond the input represented in dst;
// retrying with the same reader does not resume at the first unencoded byte.
func CompressToWriter(dst io.Writer, src io.Reader, opts *CompressOptions) (int64, int64, error) {
	if dst == nil {
		return 0, 0, ErrNilWriter
	}

	if src == nil {
		return 0, 0, ErrNilReader
	}

	normalized, err := normalizeCompressOptions(opts)
	if err != nil {
		return 0, 0, err
	}

	if normalized.searchLimit <= 0 {
		return compressLiteralsToWriter(dst, src, normalized.checksum)
	}

	minMatch := normalized.minMatchLength
	searchLimit := normalized.searchLimit
	signed := normalized.checksum == ChecksumSigned
	source := &compressByteSource{
		base:   src,
		buf:    make([]byte, compressReadBufferSize),
		signed: signed,
	}
	countingWriter := &countingWriter{base: dst}
	lookaheadSize := MaxMatch + minMatch - 1
	lookahead := make([]byte, 0, lookaheadSize)

	var (
		sourceErr error
		streamPos int64
	)

	// fillLookahead reads until window reaches MaxMatch or source EOF.
	fillLookahead := func() error {
		for len(lookahead) < lookaheadSize && sourceErr == nil {
			oldLen := len(lookahead)
			lookahead = lookahead[:cap(lookahead)]
			n, readErr := source.read(lookahead[oldLen:])
			lookahead = lookahead[:oldLen+n]

			if errors.Is(readErr, io.EOF) {
				return nil
			}

			if readErr != nil {
				if len(lookahead) > 0 || streamPos > 0 {
					sourceErr = readErr

					return nil
				}

				return readErr
			}
		}

		return nil
	}

	if err := fillLookahead(); err != nil {
		return source.count, countingWriter.count, err
	}

	if len(lookahead) == 0 {
		return 0, 0, ErrEmptyInput
	}

	history := make([]byte, WindowSize)
	historyPos := 0
	finder := new(streamMatchFinder)

	// advance commits n bytes from lookahead into history and checksum.
	advance := func(n int) {
		for i := range n {
			b := lookahead[i]
			history[historyPos] = b
			historyPos = (historyPos + 1) & windowMask
		}

		finder.insertRange(lookahead, streamPos, n, minMatch)

		streamPos += int64(n)
		copy(lookahead, lookahead[n:])

		lookahead = lookahead[:len(lookahead)-n]
	}

	// findBestMatch finds longest previous match for current lookahead.
	findBestMatch := func() (int, int) {
		return finder.find(history, historyPos, lookahead, streamPos, searchLimit, minMatch)
	}

	var (
		flagByte byte
		bitCount int
		chunk    = make([]byte, 1, 1+FlagBits*2)
	)

	// flushChunk writes one pending 8-slot chunk (flags + payload bytes).
	flushChunk := func() error {
		if bitCount == 0 {
			return nil
		}

		chunk[0] = flagByte
		if _, writeErr := countingWriter.Write(chunk); writeErr != nil {
			return writeErr
		}

		flagByte = 0
		bitCount = 0
		chunk = chunk[:1]

		return nil
	}

	// emitLiteral appends literal token into current chunk.
	emitLiteral := func(b byte) error {
		flagByte |= 1 << bitCount

		chunk = append(chunk, b)
		bitCount++

		if bitCount == FlagBits {
			return flushChunk()
		}

		return nil
	}

	// emitPointer appends back-reference token into current chunk.
	emitPointer := func(offset int, length int) error {
		maxEncLen := minMatch + 15
		if length > maxEncLen {
			length = maxEncLen
		}

		low := offset & 0xFF
		hi4 := (offset & 0x0F00) << 4
		pLen := (length - minMatch) << 8
		pointer := uint16(hi4 | low | pLen) // #nosec G115
		chunk = append(chunk, byte(pointer&0xFF), byte(pointer>>8))
		bitCount++

		if bitCount == FlagBits {
			return flushChunk()
		}

		return nil
	}

	for len(lookahead) > 0 {
		bestLen, bestOff := findBestMatch()
		if bestLen >= minMatch {
			maxEncLen := minMatch + 15
			if bestLen > maxEncLen {
				bestLen = maxEncLen
			}

			if err := emitPointer(bestOff, bestLen); err != nil {
				return source.count, countingWriter.count, err
			}

			advance(bestLen)

			if err := fillLookahead(); err != nil {
				return source.count, countingWriter.count, err
			}
		} else {
			if err := emitLiteral(lookahead[0]); err != nil {
				return source.count, countingWriter.count, err
			}

			advance(1)

			if sourceErr == nil {
				b, readErr := source.readByte()
				if readErr == nil {
					lookahead = append(lookahead, b)
				} else if !errors.Is(readErr, io.EOF) {
					sourceErr = readErr
				}
			}
		}
	}

	if err := flushChunk(); err != nil {
		return source.count, countingWriter.count, err
	}

	if sourceErr != nil {
		return source.count, countingWriter.count, sourceErr
	}

	var checksumBytes [4]byte

	binary.LittleEndian.PutUint32(
		checksumBytes[:],
		uint32(source.checksum),
	) // #nosec G115 // store checksum bit pattern

	if _, err := countingWriter.Write(checksumBytes[:]); err != nil {
		return source.count, countingWriter.count, err
	}

	return source.count, countingWriter.count, nil
}

// compressLiteralsToWriter encodes source chunks without match-finder state.
func compressLiteralsToWriter(dst io.Writer, src io.Reader, checksumMode ChecksumMode) (int64, int64, error) {
	inputSize := compressReadBufferSize + FlagBits - 1
	outputSize := compressReadBufferSize + compressReadBufferSize/FlagBits + FlagBits
	workspace := make([]byte, inputSize+outputSize)
	input := workspace[:inputSize]
	output := workspace[inputSize:]
	inputCount := int64(0)
	written := int64(0)
	carryLen := 0
	outputPos := 0

	var checksum int32

	signed := checksumMode == ChecksumSigned

	write := func(data []byte) error {
		n, err := dst.Write(data)
		written += int64(n)

		if err == nil && n < len(data) {
			return io.ErrShortWrite
		}

		return err
	}

	flushOutput := func() error {
		if outputPos == 0 {
			return nil
		}

		if err := write(output[:outputPos]); err != nil {
			return err
		}

		outputPos = 0

		return nil
	}

	writeCarry := func() error {
		if carryLen == 0 {
			return nil
		}

		if len(output)-outputPos < 1+carryLen {
			if err := flushOutput(); err != nil {
				return err
			}
		}

		output[outputPos] = byte((1 << carryLen) - 1)
		outputPos++
		copy(output[outputPos:outputPos+carryLen], input[:carryLen])

		outputPos += carryLen
		carryLen = 0

		return nil
	}

	for {
		n, readErr := src.Read(input[carryLen : carryLen+compressReadBufferSize])
		inputCount += int64(n)
		inputLen := carryLen + n
		completeLen := inputLen &^ (FlagBits - 1)

		if completeLen > 0 {
			if signed {
				checksum += sumSigned(input[:completeLen])
			} else {
				checksum += sumUnsigned(input[:completeLen])
			}

			for pos := 0; pos < completeLen; pos += FlagBits {
				if len(output)-outputPos < FlagBits+1 {
					if err := flushOutput(); err != nil {
						return inputCount, written, err
					}
				}

				output[outputPos] = 0xff
				outputPos++
				copy(output[outputPos:outputPos+FlagBits], input[pos:pos+FlagBits])

				outputPos += FlagBits
			}
		}

		carryLen = inputLen - completeLen
		copy(input[:carryLen], input[completeLen:inputLen])

		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				if err := writeCarry(); err != nil {
					return inputCount, written, err
				}

				if err := flushOutput(); err != nil {
					return inputCount, written, err
				}

				return inputCount, written, readErr
			}

			if inputCount == 0 {
				return 0, written, ErrEmptyInput
			}

			if carryLen > 0 {
				if signed {
					checksum += sumSigned(input[:carryLen])
				} else {
					checksum += sumUnsigned(input[:carryLen])
				}
			}

			if err := writeCarry(); err != nil {
				return inputCount, written, err
			}

			if err := flushOutput(); err != nil {
				return inputCount, written, err
			}

			var checksumBytes [4]byte

			binary.LittleEndian.PutUint32(
				checksumBytes[:],
				uint32(checksum),
			) // #nosec G115 // store checksum bit pattern

			if err := write(checksumBytes[:]); err != nil {
				return inputCount, written, err
			}

			return inputCount, written, nil
		}

		if n == 0 {
			if err := writeCarry(); err != nil {
				return inputCount, written, err
			}

			if err := flushOutput(); err != nil {
				return inputCount, written, err
			}

			return inputCount, written, io.ErrNoProgress
		}
	}
}

// find returns the longest indexed stream match and its backward offset.
func (finder *streamMatchFinder) find(
	history []byte,
	historyPos int,
	lookahead []byte,
	pos int64,
	limit int,
	minMatch int,
) (int, int) {
	maxLen := min(minMatch+15, len(lookahead))
	if limit <= 0 || maxLen < minMatch {
		return 0, 0
	}

	hash := matchHashPrefix(lookahead, minMatch)
	candidate := finder.head[hash] - 1
	bestLen := 0
	bestOff := 0

	for candidate >= 0 {
		distance := pos - candidate
		if distance > int64(limit) {
			break
		}

		offset := int(distance)
		candidateMaxLen := maxLen

		if candidateMaxLen <= bestLen {
			candidate = finder.chain[int(candidate)&windowMask] - 1

			continue
		}

		historyStart := (historyPos - offset) & windowMask
		matchByte := history[(historyStart+bestLen)&windowMask]

		if bestLen >= offset {
			matchByte = lookahead[bestLen-offset]
		}

		if bestLen == 0 || matchByte == lookahead[bestLen] {
			var length int

			if offset >= candidateMaxLen {
				length = streamMatchLength(history, historyStart, lookahead, candidateMaxLen)
			} else {
				length = streamOverlapMatchLength(history, historyStart, offset, lookahead, candidateMaxLen)
			}

			if length > bestLen {
				bestLen = length
				bestOff = offset

				if bestLen == maxLen {
					break
				}
			}
		}

		candidate = finder.chain[int(candidate)&windowMask] - 1
	}

	return bestLen, bestOff
}

// streamMatchLength compares a non-overlapping match across the history ring.
func streamMatchLength(history []byte, historyStart int, lookahead []byte, maxLen int) int {
	firstLen := min(maxLen, len(history)-historyStart)
	matched := matchLength(history[historyStart:], lookahead, firstLen)

	if matched != firstLen {
		return matched
	}

	if firstLen < maxLen {
		wrappedLen := maxLen - firstLen
		matched = matchLength(history, lookahead[firstLen:], wrappedLen)

		if matched != wrappedLen {
			return firstLen + matched
		}
	}

	return maxLen
}

// streamOverlapMatchLength compares a match that repeats from lookahead at offset.
func streamOverlapMatchLength(history []byte, historyStart, offset int, lookahead []byte, maxLen int) int {
	historyLen := min(offset, maxLen)
	firstLen := min(historyLen, len(history)-historyStart)
	matched := matchLength(history[historyStart:], lookahead, firstLen)

	if matched != firstLen {
		return matched
	}

	if firstLen < historyLen {
		wrappedLen := historyLen - firstLen
		matched = matchLength(history, lookahead[firstLen:], wrappedLen)

		if matched != wrappedLen {
			return firstLen + matched
		}
	}

	if historyLen == maxLen {
		return maxLen
	}

	return historyLen + matchLength(lookahead, lookahead[offset:], maxLen-offset)
}

// insertRange indexes consecutive stream positions consumed by one token.
func (finder *streamMatchFinder) insertRange(lookahead []byte, pos int64, length, minMatch int) {
	for index := range length {
		finder.insert(lookahead[index:], pos+int64(index), minMatch)
	}
}

// insert adds one absolute stream position to its hash chain.
func (finder *streamMatchFinder) insert(prefix []byte, pos int64, minMatch int) {
	if len(prefix) < minMatch {
		return
	}

	hash := matchHashPrefix(prefix, minMatch)
	finder.chain[int(pos)&windowMask] = finder.head[hash]
	finder.head[hash] = pos + 1
}

// writeFullOnce writes p without retrying and rejects a short nil-error write.
func writeFullOnce(writer io.Writer, p []byte) error {
	n, err := writer.Write(p)
	if err != nil {
		return err
	}

	if n < len(p) {
		return io.ErrShortWrite
	}

	return nil
}
