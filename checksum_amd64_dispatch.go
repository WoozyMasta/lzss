// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Maxim Levchenko (WoozyMasta)
// Source: github.com/woozymasta/lzss

//go:build amd64

package lzss

//go:generate go run checksum_amd64_avo.go -out checksum_amd64.s -stubs checksum_amd64.go

// checksumSSE2Threshold avoids SIMD call overhead for smaller inputs.
const checksumSSE2Threshold = 16

// sumUnsigned selects SSE2 only when its setup cost is amortized.
func sumUnsigned(data []byte) int32 {
	if len(data) < checksumSSE2Threshold {
		return sumUnsignedPure(data)
	}

	return sumUnsignedSSE2(data)
}

// sumSigned selects SSE2 only when its setup cost is amortized.
func sumSigned(data []byte) int32 {
	if len(data) < checksumSSE2Threshold {
		return sumSignedPure(data)
	}

	return sumSignedSSE2(data)
}
