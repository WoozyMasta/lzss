// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/lzss

package lzss

import "testing"

// TestStreamMatchLengthParity checks non-overlapping matches across ring wrap.
func TestStreamMatchLengthParity(t *testing.T) {
	const lookaheadSize = MaxMatch + MinMatchDefault - 1

	history := make([]byte, WindowSize)

	for index := range history {
		history[index] = byte((index*37 + index/7) & 0xff)
	}

	starts := []int{0, WindowSize - 1, WindowSize - 7}
	offsets := make([]int, 0, lookaheadSize+2)

	for offset := 1; offset <= lookaheadSize+1; offset++ {
		offsets = append(offsets, offset)
	}

	offsets = append(offsets, WindowSize-1, WindowSize)

	for _, historyStart := range starts {
		for _, offset := range offsets {
			lookahead := make([]byte, lookaheadSize)
			for index := range lookahead {
				lookahead[index] = history[(historyStart+index)&windowMask]
			}

			for mismatchAt := -1; mismatchAt < len(lookahead); mismatchAt++ {
				candidate := append([]byte(nil), lookahead...)
				if mismatchAt >= 0 {
					candidate[mismatchAt] ^= 0xff
				}

				maxMatch := min(len(candidate), offset)
				for maxLen := 0; maxLen <= maxMatch; maxLen++ {
					want := referenceStreamMatchLength(history, historyStart, candidate, maxLen)
					got := streamMatchLength(history, historyStart, candidate, maxLen)

					if got != want {
						t.Fatalf(
							"start=%d offset=%d mismatch=%d maxLen=%d: got=%d want=%d",
							historyStart, offset, mismatchAt, maxLen, got, want,
						)
					}
				}
			}
		}
	}
}

// TestStreamOverlapMatchLengthParity checks overlapping matches across ring wrap.
func TestStreamOverlapMatchLengthParity(t *testing.T) {
	const lookaheadSize = MaxMatch + MinMatchDefault - 1

	history := make([]byte, WindowSize)

	for index := range history {
		history[index] = byte((index*37 + index/7) & 0xff)
	}

	starts := []int{0, WindowSize - 1, WindowSize - 7}
	offsets := make([]int, 0, lookaheadSize+1)

	for offset := 1; offset <= lookaheadSize+1; offset++ {
		offsets = append(offsets, offset)
	}

	for _, historyStart := range starts {
		for _, offset := range offsets {
			lookahead := make([]byte, lookaheadSize)
			for index := range lookahead {
				if index < offset {
					lookahead[index] = history[(historyStart+index)&windowMask]
				} else {
					lookahead[index] = lookahead[index-offset]
				}
			}

			for mismatchAt := -1; mismatchAt < len(lookahead); mismatchAt++ {
				candidate := append([]byte(nil), lookahead...)
				if mismatchAt >= 0 {
					candidate[mismatchAt] ^= 0xff
				}

				for maxLen := 0; maxLen <= len(candidate); maxLen++ {
					want := referenceStreamOverlapMatchLength(history, historyStart, offset, candidate, maxLen)
					got := streamOverlapMatchLength(history, historyStart, offset, candidate, maxLen)

					if got != want {
						t.Fatalf(
							"start=%d offset=%d mismatch=%d maxLen=%d: got=%d want=%d",
							historyStart, offset, mismatchAt, maxLen, got, want,
						)
					}
				}
			}
		}
	}
}

// referenceStreamMatchLength compares history and lookahead byte by byte.
func referenceStreamMatchLength(history []byte, historyStart int, lookahead []byte, maxLen int) int {
	length := 0
	for length < maxLen && history[(historyStart+length)&windowMask] == lookahead[length] {
		length++
	}

	return length
}

// referenceStreamOverlapMatchLength models decoder self-copy byte by byte.
func referenceStreamOverlapMatchLength(history []byte, historyStart, offset int, lookahead []byte, maxLen int) int {
	length := 0
	for length < maxLen {
		var expected byte

		if length < offset {
			expected = history[(historyStart+length)&windowMask]
		} else {
			expected = lookahead[length-offset]
		}

		if expected != lookahead[length] {
			break
		}

		length++
	}

	return length
}
