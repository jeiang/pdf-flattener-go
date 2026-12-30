//go:build !purego

#include "go_asm.h"
#include "textflag.h"

// The code between the passes and after the last one has all units of a stripe at once, each
// in 64 bits of a vector.

// STRIPES prepares to go over the units of stripes: R12 is the lanes, SI and BX are the
// blocks and their number.
#define STRIPES \
	MOVQ      l+0(FP), R12            \
	MOVQ      blocks+8(FP), SI        \
	MOVQ      n+16(FP), BX            \
	VMOVDQA64 lanes_rows(R12), Z31    \
	VMOVDQA64 lanes_even(R12), Z30    \
	VMOVDQA64 lanes_uneven(R12), Z29  \
	VMOVDQA64 lanes_nibble(R12), Z28  \
	VMOVDQA64 lanes_top(R12), Z27

// INNER makes sets of units from the windows in W, one in either half of V. SPARE may be W.
#define INNER(W, V, SPARE) \
	VPMULTISHIFTQB W, Z30, V            \
	VPMULTISHIFTQB W, Z29, SPARE        \
	VPTERNLOGQ     $0xe4, Z28, SPARE, V // V & nibble | SPARE &^ nibble

// NEIGHBORS turns the windows in W into those with the neighbors of what is in them.
#define NEIGHBORS(W, SPARE, SPARE2) \
	VPADDQ     W, W, SPARE              \
	VPSRLQ     $1, W, SPARE2            \
	VPTERNLOGQ $0xfe, SPARE2, SPARE, W  \
	VPORQ      SPARE2, SPARE, SPARE     \ // above and below
	VPSLLQ     $6, W, SPARE2            \
	VPSRLQ     $6, W, W                 \
	VPTERNLOGQ $0xfe, SPARE2, SPARE, W

// SUMS adds up the eight pairs of counts in Z17 and writes them to block R8.
#define SUMS \
	VEXTRACTI64X4 $1, Z17, Y16         \
	VPADDD        Y16, Y17, Y17        \
	VEXTRACTI64X2 $1, Y17, X16         \
	VPADDD        X16, X17, X17        \
	VPSHUFD       $0x4e, X17, X16      \
	VPADDD        X16, X17, X17        \
	VMOVQ         X17, laneBlock_weight(R8)

// OUTPUT prepares to write block R8 to rows R9 bytes apart from DI on. Coefficients there have
// 1<<SIZE bytes.
#define OUTPUT(SIZE) \
	MOVQ         l+0(FP), R12               \
	MOVQ         b+8(FP), R8                \
	MOVQ         dst+16(FP), DI             \
	MOVQ         stride+24(FP), R9          \
	SHLQ         $SIZE, R9                  \
	LEAQ         (R9)(R9*2), R10            \
	MOVQ         columns+32(FP), DX         \
	VPBROADCASTQ half+40(FP), Z26           \
	MOVL         laneBlock_stripes(R8), CX  \
	LEAQ         laneBlock_planes(R8), SI   \
	VMOVDQA64    lanes_rows(R12), Z31       \
	VMOVDQA64    lanes_even(R12), Z30       \
	VMOVDQA64    lanes_uneven(R12), Z29     \
	VMOVDQA64    lanes_nibble(R12), Z28     \
	VMOVDQA64    lanes_bytes(R12), Z25      \
	VMOVDQA64    lanes_select8(R12), Z24    \
	VMOVDQA64    (lanes_pick+0)(R12), Z20   \
	VMOVDQA64    (lanes_pick+64)(R12), Z21  \
	VMOVDQA64    (lanes_pick+128)(R12), Z22 \
	VMOVDQA64    (lanes_pick+192)(R12), Z23

// PLANES ends the last two bit planes of a stripe and sets K1 to K4 to the negative
// coefficients in its rows. R11 is at the units. Z26 is zero, or has all bits set if the
// last pass was a significance pass: then the older coefficients have no bit in this plane,
// which puts them in the middle of their interval.
#define PLANES \
	VPERMB       (laneBlock_sig+64)(R11), Z31, Z0    \
	INNER(Z0, Z1, Z2)                                \
	VPERMB       (laneBlock_neg+64)(R11), Z31, Z0    \
	INNER(Z0, Z3, Z0)                                \
	VPSHUFBITQMB (lanes_signs+0)(R12), Z3, K1        \
	VPSHUFBITQMB (lanes_signs+64)(R12), Z3, K2       \
	VPSHUFBITQMB (lanes_signs+128)(R12), Z3, K3      \
	VPSHUFBITQMB (lanes_signs+192)(R12), Z3, K4      \
	LEAQ         (laneBlock_valid+64)(R8), BX        \
	LEAQ         laneBlock_valid(R8), AX             \
	SUBL         $1, CX                              \
	CMOVQEQ      AX, BX                              \
	VMOVDQA64    laneBlock_units(R11), Z4            \
	VMOVDQA64    laneBlock_older(R11), Z5            \
	VPSRLQ       $32, Z5, Z6                         \
	VPANDQ       Z6, Z5, Z5                          \
	VPANDNQ      Z5, Z26, Z5                         \
	VPANDNQ      (BX), Z4, Z6                        \
	VPTERNLOGQ   $0xf8, Z26, Z6, Z5                  \ // Z5 | Z6 & Z26
	VPTERNLOGQ   $0xf8, Z1, Z4, Z5                   \ // Z5 | Z4 & Z1
	VPTERNLOGQ   $0xd0, Z26, Z4, Z1                  \ // Z1 & (Z4 | ^Z26)
	VPMOVQD      Z5, (14*32)(SI)                     \
	VPMOVQD      Z1, (15*32)(SI)

// PART writes 16 columns, whose bits are in V, to AT, and those of the other planes above
// if there are any in W.
#define PART(V, W, AT, MAKE, STORE, DONE) \
	BZHIL          DX, R14, AX      \
	KMOVW          AX, K5           \
	VPERMB         V, Z25, V        \
	VGF2P8AFFINEQB $0, V, Z24, V    \
	VPSHUFB        Z20, V, Z0       \
	VPSHUFB        Z21, V, Z1       \
	VPSHUFB        Z22, V, Z2       \
	VPSHUFB        Z23, V, Z3       \
	TESTL          BX, BX           \
	JEQ            DONE             \
	VPERMB         W, Z25, W        \
	VGF2P8AFFINEQB $0, W, Z24, W    \
	VPSHUFB        (lanes_pickUp+0)(R12), W, Z4   \
	VPSHUFB        (lanes_pickUp+64)(R12), W, Z5  \
	VPSHUFB        (lanes_pickUp+128)(R12), W, Z6 \
	VPSHUFB        (lanes_pickUp+192)(R12), W, Z7 \
	VPORD          Z4, Z0, Z0       \
	VPORD          Z5, Z1, Z1       \
	VPORD          Z6, Z2, Z2       \
	VPORD          Z7, Z3, Z3       \
DONE:                               \
	MAKE(Z0, K1)                    \
	MAKE(Z1, K2)                    \
	MAKE(Z2, K3)                    \
	MAKE(Z3, K4)                    \
	STORE          Z0, K5, AT(DI)          \
	STORE          Z1, K5, AT(DI)(R9*1)    \
	STORE          Z2, K5, AT(DI)(R9*2)    \
	STORE          Z3, K5, AT(DI)(R10*1)   \
	KSHIFTRQ       $16, K1, K1      \
	KSHIFTRQ       $16, K2, K2      \
	KSHIFTRQ       $16, K3, K3      \
	KSHIFTRQ       $16, K4, K4

#define INTEGER(V, K) \
	VPSLLD X27, V, V      \
	VPSRLD $1, V, V       \
	VPSUBD V, Z19, K, V

#define FLOAT(V, K) \
	VCVTDQ2PS V, V         \
	VMULPS    Z27, V, V    \
	VPORD     Z19, V, K, V

// WRITE writes all stripes. AT1 to AT3 are 16, 32, and 48 columns.
#define WRITE(MAKE, STORE, AT1, AT2, AT3) \
	MOVQ       R8, R11                       \
	MOVL       $0xffff, R14                  \
stripe:                                      \
	PLANES                                   \
	VMOVDQA64  (8*32)(SI), Z8                \
	VMOVDQA64  (10*32)(SI), Z9               \
	VMOVDQA64  (12*32)(SI), Z10              \
	VMOVDQA64  (14*32)(SI), Z11              \
	MOVQ       deep+48(FP), BX               \
	VMOVDQA64  (0*32)(SI), Z4                \
	VMOVDQA64  (2*32)(SI), Z5                \
	VMOVDQA64  (4*32)(SI), Z6                \
	VMOVDQA64  (6*32)(SI), Z7                \
	VSHUFI64X2 $0x88, Z9, Z8, Z12            \
	VSHUFI64X2 $0x88, Z11, Z10, Z13          \
	VSHUFI64X2 $0xdd, Z9, Z8, Z14            \
	VSHUFI64X2 $0xdd, Z11, Z10, Z15          \
	VSHUFI64X2 $0x88, Z5, Z4, Z8             \
	VSHUFI64X2 $0x88, Z7, Z6, Z9             \
	VSHUFI64X2 $0xdd, Z5, Z4, Z10            \
	VSHUFI64X2 $0xdd, Z7, Z6, Z11            \
	VPUNPCKLQDQ Z13, Z12, Z16                \
	VPUNPCKLQDQ Z9, Z8, Z17                  \
	PART(Z16, Z17, 0, MAKE, STORE, done0)    \
	SUBL       $16, DX                       \
	JLE        last                          \
	VPUNPCKHQDQ Z13, Z12, Z16                \
	VPUNPCKHQDQ Z9, Z8, Z17                  \
	PART(Z16, Z17, AT1, MAKE, STORE, done1)  \
	SUBL       $16, DX                       \
	JLE        last                          \
	VPUNPCKLQDQ Z15, Z14, Z16                \
	VPUNPCKLQDQ Z11, Z10, Z17                \
	PART(Z16, Z17, AT2, MAKE, STORE, done2)  \
	SUBL       $16, DX                       \
	JLE        last                          \
	VPUNPCKHQDQ Z15, Z14, Z16                \
	VPUNPCKHQDQ Z11, Z10, Z17                \
	PART(Z16, Z17, AT3, MAKE, STORE, done3)  \
last:                                        \
	MOVQ       columns+32(FP), DX            \
	ADDQ       $64, R11                      \
	ADDQ       $(4*const_lanePlanes*8), SI   \
	LEAQ       (DI)(R9*4), DI                \
	TESTL      CX, CX                        \
	JNE        stripe                        \
	VZEROUPPER                               \
	RET

// func beforeSignificance(l *lanes, blocks **laneBlock, n int)
TEXT ·beforeSignificance(SB), NOSPLIT, $0-24
	STRIPES

block:
	MOVQ    (SI), R8
	ADDQ    $8, SI
	MOVQ    R8, R9 // at the stripe
	MOVL    laneBlock_stripes(R8), CX
	MOVL    laneBlock_plane(R8), AX
	INCL    laneBlock_plane(R8)
	SHLL    $5, AX
	LEAQ    laneBlock_planes(R8)(AX*1), DI
	XORL    R10, R10
	VPXORQ  Z17, Z17, Z17

stripe:
	LEAQ           (laneBlock_valid+64)(R8), R11
	LEAQ           laneBlock_valid(R8), AX
	SUBL           $1, CX
	CMOVQEQ        AX, R11
	VPERMB         (laneBlock_sig+64)(R9), Z31, Z0
	INNER(Z0, Z1, Z2)

	// What became significant, and the bits of what was so before
	VMOVDQA64      laneBlock_units(R9), Z3
	VMOVDQA64      laneBlock_older(R9), Z4
	VPSRLQ         $32, Z4, Z5
	VPANDQ         Z5, Z4, Z4
	VPTERNLOGQ     $0xf8, Z1, Z3, Z4 // Z4 | Z3 & Z1
	VPMOVQD        Z4, (DI)

	VPANDNQ        (R11), Z1, Z3
	VPSLLQ         $32, Z3, Z6
	NEIGHBORS(Z0, Z4, Z5)
	INNER(Z0, Z1, Z0)
	VPTERNLOGQ     $0xf8, Z6, Z1, Z3 // Z3 | Z1 & Z6
	VMOVDQA64      Z3, laneBlock_units(R9)
	VPTESTMQ       Z6, Z6, K1
	VPTESTMQ       Z27, Z3, K2
	KMOVB          K1, laneBlock_open(R8)(R10*1)
	KMOVB          K2, laneBlock_todo(R8)(R10*1)
	VPOPCNTD       Z3, Z3
	VPADDD         Z3, Z17, Z17
	ADDQ           $64, R9
	ADDQ           $(4*const_lanePlanes*8), DI
	INCL           R10
	TESTL          CX, CX
	JNE            stripe
	SUMS
	DECQ           BX
	JNE            block
	VZEROUPPER
	RET

// func afterSignificance(l *lanes, blocks **laneBlock, n int)
TEXT ·afterSignificance(SB), NOSPLIT, $0-24
	STRIPES
	VMOVDQA64 lanes_window(R12), Z26
	VMOVDQA64 lanes_notBelow(R12), Z25
	VMOVDQA64 lanes_above(R12), Z24

block:
	MOVQ   (SI), R8
	ADDQ   $8, SI
	MOVQ   R8, R9
	MOVL   laneBlock_stripes(R8), CX
	XORL   R10, R10
	VPXORQ Z17, Z17, Z17

stripe:
	LEAQ       (laneBlock_valid+64)(R8), R11
	LEAQ       laneBlock_valid(R8), AX
	SUBL       $1, CX
	CMOVQEQ    AX, R11
	VPERMB     (laneBlock_sig+64)(R9), Z31, Z0
	VMOVDQA64  laneBlock_units(R9), Z3
	VPTESTNMQ  Z26, Z0, K3 // nothing in the window

	// Neighbors of what is scanned before them: the column to the left and the coefficient
	// above, and to the right only those in the stripe above
	VPANDQ     Z25, Z0, Z1
	VPADDQ     Z1, Z1, Z2
	VPSRLQ     $1, Z1, Z5
	VPANDQ     Z24, Z1, Z7
	VPTERNLOGQ $0xfe, Z5, Z2, Z1
	VPSRLQ     $6, Z1, Z1
	VPSLLQ     $5, Z7, Z7
	VPTERNLOGQ $0xfe, Z7, Z5, Z1
	INNER(Z1, Z6, Z1)
	NEIGHBORS(Z0, Z4, Z5)
	INNER(Z0, Z7, Z0)

	// To be refined: those that were significant before
	VPANDNQ    (R11), Z3, Z1
	VMOVDQA64  laneBlock_older(R9), Z4
	VMOVDQA64  Z1, laneBlock_older(R9)
	VMOVDQA64  Z1, Z2
	VMOVDQA64  Z1, Z5
	VPTERNLOGQ $0xe0, Z7, Z4, Z2 // Z2 & (Z4 | Z7)
	VPTERNLOGQ $0xd0, Z7, Z4, Z5 // Z5 & (Z4 | ^Z7)
	VPSLLQ     $32, Z5, Z5
	VPORQ      Z5, Z2, Z2
	VMOVDQA64  Z2, laneBlock_kind(R9)
	VPTESTMQ   Z1, Z1, K1
	KMOVB      K1, laneBlock_again(R8)(R10*1)

	// Left for the cleanup pass: what was not coded in the significance pass
	VPSLLQ     $32, Z3, Z5
	VPTERNLOGQ $0x10, Z6, Z3, Z5 // Z5 &^ (Z3 | Z6)
	VPTERNLOGQ $0xd8, Z27, Z5, Z3 // the upper half of Z5 and the lower one of Z3
	VMOVDQA64  Z3, laneBlock_units(R9)
	VPTESTMQ   Z5, Z5, K2
	VPCMPEQQ   Z27, Z5, K3, K3
	KMOVB      K2, laneBlock_todo(R8)(R10*1)
	KMOVB      K3, laneBlock_open(R8)(R10*1)
	VPORQ      Z1, Z5, Z5
	VPOPCNTD   Z5, Z5
	VPSRLD     $3, Z5, Z6
	VMOVDQA64  Z6, K3, Z5 // runs take less time
	VPADDD     Z5, Z17, Z17
	ADDQ       $64, R9
	INCL       R10
	TESTL      CX, CX
	JNE        stripe
	ANDB       $0x7f, (laneBlock_open+7)(R8)
	ANDB       $0x7f, (laneBlock_open+15)(R8)
	SUMS
	DECQ       BX
	JNE        block
	VZEROUPPER
	RET

// func laneInts(l *lanes, b *laneBlock, dst *int32, stride, columns int, half, deep uint64, shift uint64)
TEXT ·laneInts(SB), NOSPLIT, $0-64
	OUTPUT(2)
	VMOVQ  shift+56(FP), X27
	VPXORQ Z19, Z19, Z19
	WRITE(INTEGER, VMOVDQU32, 64, 128, 192)

// func laneWords(l *lanes, b *laneBlock, dst *int16, stride, columns int, half, deep, shift uint64)
TEXT ·laneWords(SB), NOSPLIT, $0-64
	OUTPUT(1)
	VMOVQ  shift+56(FP), X27
	VPXORQ Z19, Z19, Z19
	WRITE(INTEGER, VPMOVDW, 32, 64, 96)

// func laneFloats(l *lanes, b *laneBlock, dst *int32, stride, columns int, half, deep uint64, scale float32)
TEXT ·laneFloats(SB), NOSPLIT, $0-60
	OUTPUT(2)
	VBROADCASTSS scale+56(FP), Z27
	VMOVDQA64    lanes_half(R12), Z19
	WRITE(FLOAT, VMOVDQU32, 64, 128, 192)
