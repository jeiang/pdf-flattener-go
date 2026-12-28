//go:build !purego

#include "go_asm.h"
#include "textflag.h"

DATA ones<>+0(SB)/8, $0x0101010101010101
GLOBL ones<>(SB), RODATA|NOPTR, $8
DATA tops<>+0(SB)/8, $0x8080808080808080
GLOBL tops<>(SB), RODATA|NOPTR, $8

// Registers of the kernels:
//
//	R8 D, R9 T, R10 S, R11 the count of known bits below them
//	R12 the symbols so far times 8, so that the last three select a byte of a word
//	R13, R14, R15 the states that the next three pixels choose from
//	SI the end of the contexts' upper parts, BP minus the number of pixels left
//	DI the states by context, CX the table
//
// Loading the states before the last three symbols are known keeps the load out of the
// chain from one symbol to the next.

// WORD loads the states of the pixel OFF/2 places on, given the symbols times 8 in
// R12 as of SH symbols before it, less one.
#define WORD4(SH, OFF, W) \
	RORXQ   $SH, R12, DX          \
	ANDL    $8, DX                \
	MOVWLZX OFF(SI)(BP*2), AX     \
	ADDL    AX, DX                \
	MOVQ    (DI)(DX*1), W

#define WORD3(SH, OFF, W) \
	MOVWLZX OFF(SI)(BP*2), AX \
	MOVQ    (DI)(AX*1), W

#define WORD2(SH, OFF, W) \
	MOVWLZX OFF(SI)(BP*2), AX \
	MOVL    (DI)(AX*1), W

// NEXT computes where the word is that LOAD loads, for the pixel three on, given the
// symbol before the current one in BX.
#define NEXT4 \
	MOVWLZX 6(SI)(BP*2), DX \
	ADDL    BX, DX

#define NEXT3 \
	MOVWLZX 6(SI)(BP*2), DX

#define PIXELS(SELECT, WORD, NEXT, LOAD, HISTORY) \
	MOVQ    m+0(FP), AX                        \
	MOVQ    cx+8(FP), DI                       \
	MOVQ    u+16(FP), SI                       \
	MOVQ    n+24(FP), BP                       \
	MOVQ    before+32(FP), R12                 \
	MOVQ    Decoder_D(AX), R8                  \
	MOVQ    Decoder_t(AX), R9                  \
	MOVQ    Decoder_s(AX), R10                 \
	MOVQ    Decoder_ct(AX), R11                \
	LEAQ    ·table(SB), CX                     \
	LEAQ    (SI)(BP*2), SI                     \
	NEGQ    BP                                 \
	SHLQ    $3, R12                            \
	WORD(3, 0, R13)                            \
	WORD(2, 2, R14)                            \
	WORD(1, 4, R15)                            \
	MOVL    R12, BX                            \
	ANDL    $8, BX                             \
	PCALIGN $32                                \
loop:                                          \
	NEXT                                       \
	SELECT  R12, R13, AX                       \
	MOVL    AX, BX                             \
	ANDL    $8, BX                             \
	ANDL    $0x7f, AX                          \
	SUBQ    (CX)(AX*8), R8                     \
	JLT     slow                               \
	ADDQ    R12, R12                           \
	ORQ     BX, R12                            \
	MOVQ    R14, R13                           \
	MOVQ    R15, R14                           \
	LOAD    (DI)(DX*1), R15                    \
	INCQ    BP                                 \
	JNZ     loop                               \
done:                                          \
	MOVQ    m+0(FP), AX                        \
	MOVQ    R8, Decoder_D(AX)                  \
	MOVQ    R9, Decoder_t(AX)                  \
	MOVQ    R10, Decoder_s(AX)                 \
	MOVQ    R11, Decoder_ct(AX)                \
	SHRQ    $3, R12                            \
	NEGQ    BP                                 \
	MOVQ    R12, after+40(FP)                  \
	MOVQ    BP, left+48(FP)                    \
	RET                                        \
slow:                                          \
	ADDQ    R9, R8                             \ // A
	MOVQ    (CX)(AX*8), DX                     \
	XORL    R15, R15                           \
	MOVQ    R8, R14                            \
	SUBQ    DX, R14                            \
	SHRQ    $63, R14                           \ // 1 if A is below Qe
	MOVQ    R10, R13                           \
	SUBQ    R8, R13                            \
	CMOVQGT R13, R10                           \ // S - A if A is below S
	CMOVQGT DX, R8                             \ // and then A is Qe
	SETGT   R15                                \
	XORL    R15, R14                           \ // 1 for the less probable symbol
	LEAL    (R14)(AX*2), R15                   \
	MOVBLZX stateTable_next(CX)(R15*1), R15               \
	MOVWLZX (SI)(BP*2), AX                     \
	RORXQ   $3, R12, DX                        \
	ANDL    $HISTORY, DX                       \
	ADDL    DX, AX                             \
	MOVB    R15, (DI)(AX*1)                    \
	SHLL    $3, R14                            \
	XORL    R14, BX                            \ // the symbol times 8
	LZCNTQ  R8, DX                             \
	DECL    DX                                 \
	SHLXQ   DX, R8, R8                         \
	SHLXQ   DX, R10, R10                       \
	SUBQ    DX, R11                            \
	JLT     fill                               \
filled:                                        \
	WORD(2, 2, R13)                            \
	WORD(1, 4, R14)                            \
	WORD(0, 6, R15)                            \
	ADDQ    R12, R12                           \
	ORQ     BX, R12                            \
	MOVQ    $(1<<62), R9                       \
	CMPQ    R10, R9                            \
	CMOVQGT R10, R9                            \
	SUBQ    R9, R8                             \
	INCQ    BP                                 \
	JNZ     loop                               \
	JMP     done                               \
fill:                                          \
	MOVQ    m+0(FP), AX                        \
	MOVQ    Decoder_pos(AX), DX                \
	MOVQ    Decoder_src+8(AX), R13             \
	SUBQ    DX, R13                            \
	CMPQ    R13, $7                            \
	JLT     hard                               \
	MOVQ    Decoder_src(AX), R13               \
	MOVQ    -1(R13)(DX*1), R13                 \ // the last byte read and seven more
	MOVQ    R13, R14                           \
	NOTQ    R14                                \
	SUBQ    ones<>(SB), R14                    \
	ANDQ    R13, R14                           \
	TESTQ   tops<>(SB), R14                    \
	JNZ     hard                               \ // one of them may be 0xff
	BSWAPQ  R13                                \
	SHLQ    $8, R13                            \
	MOVL    $47, R14                           \
	SUBL    R11, R14                           \
	MOVL    R14, R15                           \
	ANDL    $7, R14                            \ // how far the lowest byte lies above scale
	ANDL    $-8, R15                           \ // bits to read
	ADDQ    R15, R11                           \
	MOVL    R15, AX                            \
	NEGL    R15                                \
	SHRXQ   R15, R13, R13                      \
	SHLXQ   R14, R13, R13                      \
	SUBQ    R13, R10                           \
	SHRL    $3, AX                             \
	ADDQ    AX, DX                             \
	MOVQ    m+0(FP), AX                        \
	MOVQ    DX, Decoder_pos(AX)                \
	JMP     filled                             \
hard:                                          \
	ADDQ    R12, R12                           \
	ORQ     BX, R12                            \
	INCQ    BP                                 \
	JMP     done

// func pixels4AVX2(m *Decoder, cx *[1 << 16]uint8, u *uint16, n int, before uint64) (after uint64, left int)
TEXT ·pixels4AVX2(SB), NOSPLIT, $8-56
	PIXELS(SHRXQ, WORD4, NEXT4, MOVQ, 15)

// func pixels3AVX2(m *Decoder, cx *[1 << 16]uint8, u *uint16, n int, before uint64) (after uint64, left int)
TEXT ·pixels3AVX2(SB), NOSPLIT, $8-56
	PIXELS(SHRXQ, WORD3, NEXT3, MOVQ, 7)

// func pixels2AVX2(m *Decoder, cx *[1 << 16]uint8, u *uint16, n int, before uint64) (after uint64, left int)
TEXT ·pixels2AVX2(SB), NOSPLIT, $8-56
	PIXELS(SHRXL, WORD2, NEXT3, MOVL, 3)
