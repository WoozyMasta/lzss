// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/lzss

// Command asmgen generates the amd64 SSE2 checksum kernels.
// Run `make generate` to regenerate the committed assembly and Go stubs.
package main

import (
	//nolint:revive // AVO's instruction DSL uses dot imports for readable opcodes.
	. "github.com/mmcloughlin/avo/build"
	//nolint:revive // AVO's instruction DSL uses dot imports for readable operands.
	. "github.com/mmcloughlin/avo/operand"
)

// main writes the generated amd64 checksum assembly and Go stubs.
func main() {
	emitChecksum("sumUnsignedSSE2", false)
	emitChecksum("sumSignedSSE2", true)

	Generate()
}

// emitChecksum generates an SSE2 byte-sum implementation.
func emitChecksum(name string, signed bool) {
	TEXT(name, NOSPLIT, "func(data []byte) int32")
	Pragma("noescape")
	Doc(name + " returns a byte sum using SSE2 PSADBW.")

	ptr := Load(Param("data").Base(), GP64())
	n := Load(Param("data").Len(), GP64())
	originalLen := GP64()
	MOVQ(n, originalLen)

	acc := XMM()
	chunk := XMM()
	zero := XMM()
	mask := XMM()

	PXOR(zero, zero)
	PXOR(acc, acc)

	if signed {
		maskData := GP64()
		MOVQ(Imm(0x8080808080808080), maskData)
		MOVQ(maskData, mask)
		PUNPCKLQDQ(mask, mask)
	}

	Label("vector")
	CMPQ(n, Imm(16))
	JL(LabelRef("tail"))
	MOVOU(Mem{Base: ptr}, chunk)

	if signed {
		PXOR(mask, chunk)
	}

	PSADBW(zero, chunk)
	PADDQ(chunk, acc)
	ADDQ(Imm(16), ptr)
	SUBQ(Imm(16), n)
	JMP(LabelRef("vector"))

	Label("tail")

	total := GP64()
	MOVQ(acc, total)

	high := XMM()
	MOVOU(acc, high)
	PSRLDQ(Imm(8), high)

	upper := GP64()
	MOVQ(high, upper)
	ADDQ(upper, total)

	Label("scalar")
	CMPQ(n, Imm(0))
	JE(LabelRef("done"))
	MOVBQZX(Mem{Base: ptr}, upper)

	if signed {
		XORQ(Imm(0x80), upper)
	}

	ADDQ(upper, total)
	INCQ(ptr)
	DECQ(n)
	JMP(LabelRef("scalar"))

	Label("done")

	if signed {
		adjust := GP64()
		MOVQ(originalLen, adjust)
		SHLQ(Imm(7), adjust)
		SUBQ(adjust, total)
	}

	Store(total.As32(), ReturnIndex(0))
	RET()
}
