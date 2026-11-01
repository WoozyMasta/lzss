// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/lzss

package lzss

import (
	"bytes"
	"math/rand"
	"strconv"
	"testing"
)

// TestChecksumImplementationsMatchPure compares optimized checksum implementations with the pure Go implementation.
func TestChecksumImplementationsMatchPure(t *testing.T) {
	sizes := []int{0, 1, 8, 16, 32, 64, 256, 4 << 10, 64 << 10, 1 << 20, 9 << 20, 20 << 20}
	for _, size := range sizes {
		data := make([]byte, size)
		// #nosec G404 // fixed seed keeps test data reproducible.
		_, _ = rand.New(rand.NewSource(int64(size + 3))).Read(data)

		switch size {
		case 8:
			data = []byte{0x00, 0x7f, 0x80, 0xff, 0x80, 0xff, 0x7f, 0x00}

		case 9 << 20:
			data = bytes.Repeat([]byte{0xff}, size)

		case 20 << 20:
			data = bytes.Repeat([]byte{0x7f}, size)
		}

		for _, test := range []struct {
			name            string
			pure            func([]byte) int32
			implementations []struct {
				name string
				sum  func([]byte) int32
			}
		}{
			{
				name: "unsigned",
				pure: sumUnsignedPure,
				implementations: []struct {
					name string
					sum  func([]byte) int32
				}{
					{name: "sse2", sum: sumUnsignedSSE2},
					{name: "production", sum: sumUnsigned},
				},
			},
			{
				name: "signed",
				pure: sumSignedPure,
				implementations: []struct {
					name string
					sum  func([]byte) int32
				}{
					{name: "sse2", sum: sumSignedSSE2},
					{name: "production", sum: sumSigned},
				},
			},
		} {
			for _, implementation := range test.implementations {
				t.Run(test.name+"/"+implementation.name+"/"+strconv.Itoa(size), func(t *testing.T) {
					want := test.pure(data)
					if got := implementation.sum(data); got != want {
						t.Fatalf("checksum = %d, want %d", got, want)
					}
				})
			}
		}
	}
}
