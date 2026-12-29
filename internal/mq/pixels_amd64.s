//go:build !purego

#include "go_asm.h"
#include "textflag.h"

// Registers of the kernels:
//
//	R8 D, or A while a symbol is finished; R9 T, R10 S
//	R12 the symbols so far times 8, so that the last three select a byte of a word
//	R13, R14, R15 the states that the next three pixels choose from
//	AX the state of a pixel, R11 its Qe, BX 8 if its more probable symbol is 1
//	SI the end of the contexts' upper parts, BP minus the number of pixels left
//	DI the states by context, CX the table
//
// Loading the states before the last three symbols are known keeps the load out of the
// chain from one symbol to the next. While a symbol is finished that takes longer, the
// state of the next pixel is looked up for either outcome.

// WORD loads into W the states of the pixel OFF/2 places on. SH is where in R12 the
// symbol four before that pixel is, less 3.
#define WORD4(SH, OFF, W) \
RORXQ $SH, R12, W                 \
	ANDL    $8, W             \
	MOVWLZX OFF(SI)(BP*2), DX \
	ADDL    DX, W             \
	MOVQ    (DI)(W*1), W

#define WORD3(SH, OFF, W) \
MOVWLZX OFF(SI)(BP*2), W         \
	MOVQ    (DI)(W*1), W

#define WORD2(SH, OFF, W) \
MOVWLZX OFF(SI)(BP*2), W         \
	MOVL    (DI)(W*1), W

// NEXT sets DX to where the states of the pixel three on are, given the symbol before
// the current one in BX.
#define NEXT4 \
MOVWLZX 6(SI)(BP*2), DX         \
	ADDL    BX, DX

#define NEXT3 \
MOVWLZX 6(SI)(BP*2), DX

#define PIXELS(SELECT, WORD, NEXT, LOAD, HISTORY) \
MOVQ m+0(FP), AX                                \
	MOVQ    cx+8(FP), DI                    \
	MOVQ    u+16(FP), SI                    \
	MOVQ    before+32(FP), R12              \
	MOVQ    Decoder_D(AX), R8               \
	MOVQ    Decoder_t(AX), R9               \
	MOVQ    Decoder_s(AX), R10              \
	MOVQ    Decoder_ct(AX), R11             \
	MOVQ    R11, ct-8(SP)                   \
	LEAQ    ·table(SB), CX                  \
	SHLQ    $3, R12                         \
part:                                           \
	MOVQ    n+24(FP), DX                    \
	MOVL    $56, BP                         \
	CMPQ    DX, BP                          \
	CMOVQLT DX, BP                          \
	SUBQ    BP, DX                          \
	MOVQ    DX, n+24(FP)                    \ // those after this part
	MOVQ    BP, part-16(SP)                 \
	LEAQ    (SI)(BP*2), SI                  \
	NEGQ    BP                              \
	WORD(3, 0, R13)                         \
	WORD(2, 2, R14)                         \
	WORD(1, 4, R15)                         \
	MOVL    R12, BX                         \
	ANDL    $8, BX                          \
	PCALIGN $64                             \
loop:                                           \
	NEXT                                    \
	SELECT  R12, R13, AX                    \
	MOVL    AX, BX                          \
	ANDL    $8, BX                          \
	ANDL    $0x7f, AX                       \
	MOVQ    (CX)(AX*8), R11                 \
enter:                                          \
	SUBQ    R11, R8                         \
	JLT     slow                            \
	ADDQ    R12, R12                        \
	ORQ     BX, R12                         \
	MOVQ    R14, R13                        \
	MOVQ    R15, R14                        \
	LOAD    (DI)(DX*1), R15                 \
	INCQ    BP                              \
	JNZ     loop                            \
done:                                           \
	MOVQ    part-16(SP), BX                 \ // how many symbols there are
	MOVQ    x+48(FP), DX                    \
	MOVQ    DX, R13                         \
	SHRQ    $6, R13                         \
	MOVQ    row+40(FP), R14                 \
	LEAQ    (R14)(R13*8), R14               \
	MOVQ    R12, R13                        \
	SHRQ    $3, R13                         \
	MOVQ    BX, R15                         \
	NEGQ    R15                             \
	SHLXQ   R15, R13, R13                   \ // at the top
	SHRXQ   DX, R13, R15                    \
	ORQ     R15, (R14)                      \
	MOVQ    DX, R15                         \
	NOTQ    R15                             \
	ADDQ    R13, R13                        \
	SHLXQ   R15, R13, R13                   \
	ORQ     R13, 8(R14)                     \
	ADDQ    BX, DX                          \
	MOVQ    DX, x+48(FP)                    \
	CMPQ    n+24(FP), $0                    \
	JNE     part                            \
	MOVQ    m+0(FP), AX                     \
	MOVQ    ct-8(SP), R11                   \
	MOVQ    R8, Decoder_D(AX)               \
	MOVQ    R9, Decoder_t(AX)               \
	MOVQ    R10, Decoder_s(AX)              \
	MOVQ    R11, Decoder_ct(AX)             \
	SHRQ    $3, R12                         \
	MOVQ    R12, after+56(FP)               \
	RET                                     \
	PCALIGN $64                             \
slow:                                           \
	ADDQ    R9, R8                          \ // A
	LEAQ    (BX)(R12*2), R12                \ // the symbols if this is the more probable one
	MOVQ    R8, R9                          \
	SUBQ    R11, R9                         \
	SHRQ    $63, R9                         \ // 1 if A is below Qe
	MOVQ    R10, R13                        \
	SUBQ    R8, R13                         \
	CMOVQGT R13, R10                        \ // S - A if A is below S
	CMOVQGT R11, R8                         \ // and then A is Qe
	SETGT   R13                             \
	XORL    R13, R9                         \
	ANDL    $1, R9                          \ // 1 for the less probable symbol
	LZCNTQ  R8, DX                          \
	DECL    DX                              \
	SHLXQ   DX, R8, R8                      \
	SHLXQ   DX, R10, R10                    \
	SUBQ    DX, ct-8(SP)                    \
	MOVQ    R12, R13                        \
	XORQ    $8, R13                         \ // the symbols if this is the less probable one
	LEAL    (R9)(AX*2), R15                 \
	SELECT  R12, R14, AX                    \ // the state of the next pixel in the first case
	SELECT  R13, R14, R14                   \ // and in the second
	ANDL    $0x7f, AX                       \
	ANDL    $0x7f, R14                      \
	MOVQ    (CX)(AX*8), R11                 \
	MOVBLZX stateTable_next(CX)(R15*1), R15 \
	MOVWLZX (SI)(BP*2), BX                  \
	RORXQ   $4, R12, DX                     \
	ANDL    $HISTORY, DX                    \
	ADDL    BX, DX                          \
	MOVB    R15, (DI)(DX*1)                 \
	MOVQ    (CX)(R14*8), BX                 \
	TESTL   R9, R9                          \
	CMOVQNE R13, R12                        \
	CMOVLNE R14, AX                         \
	CMOVQNE BX, R11                         \
	RORXQ   $3, R12, R13                    \
	ANDL    $HISTORY, R13                   \
	MOVWLZX 2(SI)(BP*2), R14                \
	ADDL    R14, R13                        \
	MOVQ    (CX)(R15*8), BX                 \
	CMPL    R13, DX                         \ // the next pixel may have the state that just changed
	CMOVLEQ R15, AX                         \
	CMOVQEQ BX, R11                         \
	MOVQ    $(1<<62), R9                    \
	CMPQ    ct-8(SP), $0                    \
	JLT     fill                            \
filled:                                         \
	CMPQ    R10, R9                         \
	CMOVQGT R10, R9                         \
	SUBQ    R9, R8                          \
	INCQ    BP                              \
	JZ      done                            \
	WORD(2, 2, R14)                         \
	WORD(1, 4, R15)                         \
	MOVL    R12, BX                         \
	ANDL    $8, BX                          \
	NEXT                                    \
	MOVL    AX, BX                          \
	ANDL    $8, BX                          \
	JMP     enter                           \
fill:                                           \
	MOVQ    m+0(FP), R9                     \
	MOVQ    Decoder_pos(R9), DX             \
	MOVQ    Decoder_src+8(R9), R13          \
	SUBQ    $8, R13                         \
	CMPQ    DX, R13                         \
	CMOVQLT DX, R13                         \ // past the end is what is at the end
	ADDQ    Decoder_src(R9), R13            \
	MOVBEQ  (R13), R13                      \
	MOVL    $47, R14                        \
	SUBL    ct-8(SP), R14                   \
	MOVL    R14, R15                        \
	ANDL    $7, R14                         \ // how far the lowest byte lies above scale
	ANDL    $-8, R15                        \ // bits to read
	ADDQ    R15, ct-8(SP)                   \
	SHRL    $3, R15                         \
	ADDQ    R15, DX                         \
	MOVQ    DX, Decoder_pos(R9)             \
	SHLL    $3, R15                         \
	NEGL    R15                             \
	SHRXQ   R15, R13, R13                   \
	SHLXQ   R14, R13, R13                   \
	SUBQ    R13, R10                        \
	MOVQ    $(1<<62), R9                    \
	JMP     filled

// func pixels4AVX2(m *Decoder, cx *[1 << 16]uint8, u *uint16, n int, before uint64, row *uint64, x int) (after uint64)
TEXT ·pixels4AVX2(SB), NOSPLIT, $32-64
	PIXELS(SHRXQ, WORD4, NEXT4, MOVQ, 15)

// func pixels3AVX2(m *Decoder, cx *[1 << 16]uint8, u *uint16, n int, before uint64, row *uint64, x int) (after uint64)
TEXT ·pixels3AVX2(SB), NOSPLIT, $32-64
	PIXELS(SHRXQ, WORD3, NEXT3, MOVQ, 7)

// func pixels2AVX2(m *Decoder, cx *[1 << 16]uint8, u *uint16, n int, before uint64, row *uint64, x int) (after uint64)
TEXT ·pixels2AVX2(SB), NOSPLIT, $32-64
	PIXELS(SHRXL, WORD2, NEXT3, MOVL, 3)

// func refinedBMI2(m *Decoder, cx *uint8, u *uint16, n, width int, history uint64, out *uint64)
//
//	R8 D, or A while a symbol is finished; R9 T, R10 S
//	R12 history
//	R13 8 if the last symbol was 1, which selects one of two states in AX
//	BX the state, R11 its Qe
//	R14 where the pixels above are in R12
//	SI, R15 the ends of u and out, BP minus the number of symbols left
//	DI the states by context, CX the table
TEXT ·refinedBMI2(SB), NOSPLIT, $8-56
	MOVQ m+0(FP), AX
	MOVQ cx+8(FP), DI
	MOVQ u+16(FP), SI
	MOVQ n+24(FP), BP
	MOVQ width+32(FP), R14
	MOVQ history+40(FP), R12
	MOVQ out+48(FP), R15
	MOVQ Decoder_D(AX), R8
	MOVQ Decoder_t(AX), R9
	MOVQ Decoder_s(AX), R10
	MOVQ Decoder_ct(AX), R11
	MOVQ R11, ct-8(SP)
	LEAQ ·table(SB), CX
	LEAQ (SI)(BP*2), SI
	LEAQ (R15)(BP*8), R15
	NEGQ BP
	INCQ R14
	MOVL R12, R13
	ANDL $8, R13
	PCALIGN $64

symbol:
	SHRXQ   R14, R12, DX
	ANDL    $14, DX
	ADDW    (SI)(BP*2), DX
	MOVWLZX (DI)(DX*1), AX
	SHRXL   R13, AX, AX
	MOVBLZX AX, BX
	MOVL    AX, R13
	ANDL    $8, R13
	MOVQ    (CX)(BX*8), R11
	SUBQ    R11, R8
	JLT     slow
	LEAQ    (R13)(R12*2), R12

next:
	MOVQ R12, (R15)(BP*8)
	INCQ BP
	JNZ  symbol

	MOVQ m+0(FP), AX
	MOVQ ct-8(SP), R11
	MOVQ R8, Decoder_D(AX)
	MOVQ R9, Decoder_t(AX)
	MOVQ R10, Decoder_s(AX)
	MOVQ R11, Decoder_ct(AX)
	RET

slow:
	ADDQ    R9, R8                          // A
	MOVQ    R8, R9
	SUBQ    R11, R9
	MOVQ    R8, AX
	SUBQ    R10, AX
	XORQ    AX, R9
	SHRQ    $63, R9                         // 1 for the less probable symbol: A is below just one of Qe and S
	NEGQ    AX
	CMOVQGT AX, R10                         // S - A if A is below S
	CMOVQGT R11, R8                         // and then A is Qe
	LEAL    (R9)(BX*2), AX
	MOVBLZX stateTable_next(CX)(AX*1), AX

	// Write both states, as they may be needed at once.
	XORL    AX, BX
	MOVL    R12, R11
	ANDL    $8, R11
	SHLXL   R11, BX, BX
	XORW    BX, (DI)(DX*1)
	SHLL    $3, R9
	XORL    R9, R13
	LEAQ    (R13)(R12*2), R12
	LZCNTQ  R8, DX
	DECL    DX
	SHLXQ   DX, R8, R8
	SHLXQ   DX, R10, R10
	MOVQ    $(1<<62), R9
	SUBQ    DX, ct-8(SP)
	JLT     fill

filled:
	CMPQ    R10, R9
	CMOVQGT R10, R9
	SUBQ    R9, R8
	JMP     next

fill:
	MOVQ    m+0(FP), R9
	MOVQ    Decoder_pos(R9), DX
	MOVQ    Decoder_src+8(R9), AX
	SUBQ    $8, AX
	CMPQ    DX, AX
	CMOVQLT DX, AX                          // past the end is what is at the end
	ADDQ    Decoder_src(R9), AX
	MOVBEQ  (AX), AX
	MOVL    $47, BX
	SUBL    ct-8(SP), BX
	MOVL    BX, R11
	ANDL    $7, BX                          // how far the lowest byte lies above scale
	ANDL    $-8, R11                        // bits to read
	ADDQ    R11, ct-8(SP)
	SHRL    $3, R11
	ADDQ    R11, DX
	MOVQ    DX, Decoder_pos(R9)
	SHLL    $3, R11
	NEGL    R11
	SHRXQ   R11, AX, AX
	SHLXQ   BX, AX, AX
	SUBQ    AX, R10
	MOVQ    $(1<<62), R9
	JMP     filled
