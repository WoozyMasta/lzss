// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/lzss

package lzss

import "testing"

// TestMaxCompressedSize checks exact literal bounds and overflow rejection.
func TestMaxCompressedSize(t *testing.T) {
	maxInt := int(^uint(0) >> 1)
	for _, test := range []struct {
		input int
		want  int
		ok    bool
	}{
		{input: 1, want: 6, ok: true},
		{input: 8, want: 13, ok: true},
		{input: 9, want: 15, ok: true},
		{input: 0},
		{input: -1},
		{input: maxInt},
	} {
		got, ok := maxCompressedSize(test.input)
		if got != test.want || ok != test.ok {
			t.Errorf("maxCompressedSize(%d)=(%d,%t), want (%d,%t)",
				test.input, got, ok, test.want, test.ok,
			)
		}
	}
}

// TestMaxAppendCompressedSize checks destination-prefix addition without allocations.
func TestMaxAppendCompressedSize(t *testing.T) {
	maxInt := int(^uint(0) >> 1)
	for _, test := range []struct {
		dstLen int
		result int
		want   int
		ok     bool
	}{
		{dstLen: 4, result: 6, want: 10, ok: true},
		{dstLen: maxInt - 4, result: 4, want: maxInt, ok: true},
		{dstLen: maxInt - 3, result: 4},
		{dstLen: -1, result: 4},
		{dstLen: 4, result: -1},
	} {
		got, ok := maxAppendCompressedSize(test.dstLen, test.result)
		if got != test.want || ok != test.ok {
			t.Errorf("maxAppendCompressedSize(%d,%d)=(%d,%t), want (%d,%t)",
				test.dstLen, test.result, got, ok, test.want, test.ok,
			)
		}
	}
}
