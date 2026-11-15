// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/lzss

package lzss

// Checksum mode constants.
const (
	// ChecksumUnsigned sums bytes as uint8 (the default for archives).
	ChecksumUnsigned ChecksumMode = iota

	// ChecksumSigned sums bytes as int8 (used by some texture formats).
	ChecksumSigned
)

// ChecksumMode defines how the 4-byte checksum is computed.
type ChecksumMode int

// Options configures decompression behavior.
//
// A nil pointer uses DefaultOptions;
// a zero value uses an unsigned checksum without verification.
type Options struct {
	// Checksum sets unsigned vs signed checksum.
	Checksum ChecksumMode

	// VerifyChecksum makes decoders return an error on checksum mismatch.
	// When false, decoders still read the checksum but ignore mismatches.
	VerifyChecksum bool

	// MinMatchLength is the minimum back-reference length used when decoding the length nibble.
	//  - 3 (default): nibble + 3 -> length 3..18.
	//  - 2: nibble + 2 -> length 2..17.
	// Zero is treated as 3.
	MinMatchLength int
}

// normalizedOptions contains validated decoder settings used by internal paths.
type normalizedOptions struct {
	checksum       ChecksumMode
	verifyChecksum bool
	minMatchLength int
}

// normalizedCompressOptions contains validated encoder settings.
type normalizedCompressOptions struct {
	checksum       ChecksumMode
	searchLimit    int
	minMatchLength int
}

// DefaultOptions returns options for default behavior: unsigned checksum, strict verification.
func DefaultOptions() *Options {
	return &Options{
		Checksum:       ChecksumUnsigned,
		VerifyChecksum: true,
	}
}

// SignedLenientOptions returns options: signed checksum, do not return error on mismatch.
func SignedLenientOptions() *Options {
	return &Options{
		Checksum:       ChecksumSigned,
		VerifyChecksum: false,
	}
}

// normalizeOptions applies defaults and validates decoder options once per API call.
func normalizeOptions(opts *Options) (normalizedOptions, error) {
	if opts == nil {
		opts = DefaultOptions()
	}

	minMatch := opts.MinMatchLength
	if minMatch == 0 {
		minMatch = MinMatchDefault
	}

	if minMatch != MinMatch2 && minMatch != MinMatchDefault {
		return normalizedOptions{}, ErrInvalidMinMatchLength
	}

	if opts.Checksum != ChecksumUnsigned && opts.Checksum != ChecksumSigned {
		return normalizedOptions{}, ErrInvalidChecksumMode
	}

	return normalizedOptions{
		checksum:       opts.Checksum,
		verifyChecksum: opts.VerifyChecksum,
		minMatchLength: minMatch,
	}, nil
}

// normalizeCompressOptions applies defaults and validates encoder options once per API call.
func normalizeCompressOptions(opts *CompressOptions) (normalizedCompressOptions, error) {
	if opts == nil {
		opts = DefaultCompressOptions()
	}

	minMatch := opts.MinMatchLength
	if minMatch == 0 {
		minMatch = MinMatchDefault
	}

	if minMatch != MinMatch2 && minMatch != MinMatchDefault {
		return normalizedCompressOptions{}, ErrInvalidMinMatchLength
	}

	if opts.Checksum != ChecksumUnsigned && opts.Checksum != ChecksumSigned {
		return normalizedCompressOptions{}, ErrInvalidChecksumMode
	}

	return normalizedCompressOptions{
		checksum:       opts.Checksum,
		searchLimit:    min(opts.SearchLimit, MaxOffset),
		minMatchLength: minMatch,
	}, nil
}
