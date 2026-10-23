// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/lzss

//go:build !amd64

package lzss

// sumUnsigned returns the unsigned checksum using the portable implementation.
func sumUnsigned(data []byte) int32 {
	return sumUnsignedPure(data)
}

// sumSigned returns the signed checksum using the portable implementation.
func sumSigned(data []byte) int32 {
	return sumSignedPure(data)
}

// sumUnsignedSSE2 keeps checksum benchmarks available on fallback architectures.
func sumUnsignedSSE2(data []byte) int32 {
	return sumUnsignedPure(data)
}

// sumSignedSSE2 keeps checksum benchmarks available on fallback architectures.
func sumSignedSSE2(data []byte) int32 {
	return sumSignedPure(data)
}
