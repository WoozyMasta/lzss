// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/lzss

package lzss

// sumUnsignedPure returns the unsigned sum of bytes as a scalar reference.
func sumUnsignedPure(data []byte) int32 {
	var s int32

	for _, b := range data {
		s += int32(b)
	}

	return s
}

// sumSignedPure returns the signed sum of bytes as a scalar reference.
func sumSignedPure(data []byte) int32 {
	var s int32

	for _, b := range data {
		s += int32(int8(b)) // #nosec G115 // checksum intentionally treats each byte as signed int8
	}

	return s
}
