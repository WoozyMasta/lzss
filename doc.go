// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/lzss

/*
Package lzss implements LZSS:8bit compression and decompression.

The format uses one flag byte for each group of eight literals or pointers.
Pointers encode a 12-bit backward offset and a 4-bit length.
The default length range is 3..18 bytes; MinMatch2 enables lengths 2..17.
The sliding window is 4096 bytes, and references before the output start use [Filler].
Each block ends with a four-byte checksum, unsigned by default.

[Compress] and [Decompress] handle byte slices.
Reader and writer variants support streaming blocks,
including blocks whose uncompressed lengths are known or provided by a callback.
See the package examples for common usage.
*/
package lzss
