//go:build !purego

#include "go_asm.h"
#include "textflag.h"

// Where the bytes that hold pixels j-3 to j+5 are in 16 bytes of a row, for 16
// pixels each. Rows are words with the leftmost pixel in the highest bit.
DATA bytes0<>+0(SB)/8, $0x0f0e000f000f000f
DATA bytes0<>+8(SB)/8, $0x0f0e0f0e0f0e0f0e
DATA bytes0<>+16(SB)/8, $0x0e0d0f0e0f0e0f0e
DATA bytes0<>+24(SB)/8, $0x0e0d0e0d0e0d0e0d
GLOBL bytes0<>(SB), RODATA|NOPTR, $32

DATA bytes16<>+0(SB)/8, $0x0d0c0e0d0e0d0e0d
DATA bytes16<>+8(SB)/8, $0x0d0c0d0c0d0c0d0c
DATA bytes16<>+16(SB)/8, $0x0c0b0d0c0d0c0d0c
DATA bytes16<>+24(SB)/8, $0x0c0b0c0b0c0b0c0b
GLOBL bytes16<>(SB), RODATA|NOPTR, $32

DATA bytes32<>+0(SB)/8, $0x0b0a0c0b0c0b0c0b
DATA bytes32<>+8(SB)/8, $0x0b0a0b0a0b0a0b0a
DATA bytes32<>+16(SB)/8, $0x0a090b0a0b0a0b0a
DATA bytes32<>+24(SB)/8, $0x0a090a090a090a09
GLOBL bytes32<>(SB), RODATA|NOPTR, $32

DATA bytes48<>+0(SB)/8, $0x0100020102010201
DATA bytes48<>+8(SB)/8, $0x0100010001000100
DATA bytes48<>+16(SB)/8, $0x000f010001000100
DATA bytes48<>+24(SB)/8, $0x000f000f000f000f
GLOBL bytes48<>(SB), RODATA|NOPTR, $32

// Factors that move pixel j-3 to the highest bit, and pixel j-2.
DATA move3<>+0(SB)/8, $0x0001008000400020
DATA move3<>+8(SB)/8, $0x0010000800040002
DATA move3<>+16(SB)/8, $0x0001008000400020
DATA move3<>+24(SB)/8, $0x0010000800040002
GLOBL move3<>(SB), RODATA|NOPTR, $32

DATA move2<>+0(SB)/8, $0x0002010000800040
DATA move2<>+8(SB)/8, $0x0020001000080004
DATA move2<>+16(SB)/8, $0x0002010000800040
DATA move2<>+24(SB)/8, $0x0020001000080004
GLOBL move2<>(SB), RODATA|NOPTR, $32

// WINDOWS takes the rows from R1 and R2 and needs what SETUP loads.
#define WINDOWS(BYTES, R1, R2, OUT) \
	VPSHUFB BYTES<>(SB), R1, Y10 \
	VPSHUFB BYTES<>(SB), R2, Y11 \
	VPMULLW Y4, Y10, Y10         \
	VPMULLW Y5, Y11, Y11         \
	VPSRLW  X8, Y10, Y10         \
	VPSRLW  X9, Y11, Y11         \
	VPAND   Y6, Y10, Y10         \
	VPAND   Y7, Y11, Y11         \
	VPOR    Y10, Y11, Y10        \
	VMOVDQU Y10, OUT(DI)

#define SETUP(P) \
	VMOVDQU      move3<>(SB), Y4          \
	VMOVDQU      move2<>(SB), Y5          \
	VPBROADCASTW placement_mask1(P), Y6   \
	VPBROADCASTW placement_mask2(P), Y7   \
	VMOVQ        placement_shift1(P), X8  \
	VMOVQ        placement_shift2(P), X9

// ALL64 sets 64 windows at DI, given the words before and at them in Y0 and Y2, and
// those at and after them in Y1 and Y3.
#define ALL64 \
	WINDOWS(bytes0, Y0, Y2, 0)   \
	WINDOWS(bytes16, Y0, Y2, 32) \
	WINDOWS(bytes32, Y0, Y2, 64) \
	WINDOWS(bytes48, Y1, Y3, 96)

// func windowsAVX2(u *[64]uint16, up1, up2 uint64, p *placement)
TEXT ·windowsAVX2(SB), NOSPLIT, $0-32
	MOVQ         u+0(FP), DI
	VPBROADCASTQ up1+8(FP), Y0
	VPBROADCASTQ up2+16(FP), Y2
	MOVQ         p+24(FP), AX
	SETUP(AX)
	VPSRLDQ      $8, Y0, Y1
	VPSRLDQ      $8, Y2, Y3
	VPSLLDQ      $8, Y0, Y0
	VPSLLDQ      $8, Y2, Y2
	ALL64
	VZEROUPPER
	RET

// NEXT sets N to the words after those of V. KEEP holds V's first word at its end for
// the four words to the left, which come next.
#define NEXT(V, KEEP, T, N) \
	VPERMQ   $0x39, V, T        \
	VPBLENDD $0xc0, KEEP, T, N  \
	VMOVDQA  T, KEEP

// AHEAD combines OUT with the pixels K places to the right in V, which N follows.
#define AHEAD(K, V, N, OUT) \
	VPSLLQ $K, V, Y9        \
	VPSRLQ $(64-K), N, Y10  \
	VPOR   Y9, OUT, OUT     \
	VPOR   Y10, OUT, OUT

// func surveyAVX2(up1, up2, mixed, start *uint64, words int, u *uint16, p *placement)
TEXT ·surveyAVX2(SB), NOSPLIT, $0-56
	MOVQ     up1+0(FP), SI
	MOVQ     up2+8(FP), DX
	MOVQ     mixed+16(FP), R8
	MOVQ     start+24(FP), R9
	MOVQ     words+32(FP), CX
	VPCMPEQD Y11, Y11, Y11
	VPXOR    Y12, Y12, Y12
	VPXOR    Y13, Y13, Y13
	VPXOR    Y14, Y14, Y14
	VPXOR    Y15, Y15, Y15

four:
	SUBQ $4, CX

	// Pixels unlike the one to their right, or unlike in the two rows.
	VMOVDQU (SI)(CX*8), Y0
	VMOVDQU (DX)(CX*8), Y1
	VPXOR   Y0, Y1, Y2
	VPSLLQ  $1, Y0, Y3
	VPXOR   Y3, Y0, Y0
	VPSLLQ  $1, Y1, Y3
	VPXOR   Y3, Y1, Y1
	VMOVDQU 8(SI)(CX*8), Y3
	VPSRLQ  $63, Y3, Y3
	VPXOR   Y3, Y0, Y0
	VMOVDQU 8(DX)(CX*8), Y3
	VPSRLQ  $63, Y3, Y3
	VPXOR   Y3, Y1, Y1
	VPOR    Y1, Y0, Y0
	VPOR    Y2, Y0, Y0
	NEXT(Y0, Y12, Y1, Y2)

	// The same for 2, 4, 6, 8, 16, and longRun+5 pixels from each on.
	VMOVDQA Y0, Y3
	AHEAD(1, Y0, Y2, Y3)
	NEXT(Y3, Y13, Y1, Y2)
	VMOVDQA Y3, Y4
	AHEAD(2, Y3, Y2, Y4)
	VMOVDQA Y4, Y5
	AHEAD(4, Y3, Y2, Y5)
	VMOVDQU Y5, (R8)(CX*8)
	NEXT(Y4, Y14, Y1, Y2)
	VMOVDQA Y4, Y5
	AHEAD(4, Y4, Y2, Y5)
	NEXT(Y5, Y15, Y1, Y2)
	VMOVDQA Y5, Y6
	AHEAD(8, Y5, Y2, Y6)
	AHEAD((const_longRun-3), Y5, Y2, Y6)
	VPXOR   Y11, Y6, Y6
	VMOVDQU Y6, (R9)(CX*8)
	TESTQ   CX, CX
	JNZ     four

	MOVQ words+32(FP), CX
	MOVQ u+40(FP), DI
	MOVQ p+48(FP), AX
	SETUP(AX)
	SUBQ $1, CX

word:
	MOVQ (R8), AX
	ORQ  8(R8), AX
	ORQ  16(R8), AX
	JZ   blank
	VBROADCASTI128 (SI), Y0
	VBROADCASTI128 8(SI), Y1
	VBROADCASTI128 (DX), Y2
	VBROADCASTI128 8(DX), Y3
	ALL64

blank:
	ADDQ $8, R8
	ADDQ $8, SI
	ADDQ $8, DX
	ADDQ $128, DI
	DECQ CX
	JNZ  word
	VZEROUPPER
	RET

// func uniformAVX2(above *uint64, stride, words int) int
TEXT ·uniformAVX2(SB), NOSPLIT, $0-32
	MOVQ     above+0(FP), SI
	MOVQ     stride+8(FP), DX
	MOVQ     words+16(FP), CX
	LEAQ     (SI)(DX*8), DX
	VPXOR    Y0, Y0, Y0
	VPCMPEQQ Y1, Y1, Y1
	VPXOR    Y2, Y2, Y2

four:
	SUBQ     $4, CX
	VMOVDQU  (DX)(CX*8), Y3
	VPCMPEQQ (SI)(CX*8), Y3, Y4
	VPCMPEQQ Y0, Y3, Y5
	VPCMPEQQ Y1, Y3, Y6
	VPOR     Y5, Y6, Y5
	VPAND    Y4, Y5, Y4
	VPSUBQ   Y4, Y2, Y2
	JNZ      four

	VEXTRACTI128 $1, Y2, X3
	VPADDQ       X3, X2, X2
	VPSRLDQ      $8, X2, X3
	VPADDQ       X3, X2, X2
	VMOVQ        X2, ret+24(FP)
	VZEROUPPER
	RET

// Which bytes of a word hold pixels x-1 to x+1, where the leftmost is that left of the
// first, for 64 pixels.
DATA near<>+0(SB)/8, $0x0706070607060706
DATA near<>+8(SB)/8, $0x0706070607060706
DATA near<>+16(SB)/8, $0x0605060506050605
DATA near<>+24(SB)/8, $0x0605060506050605
DATA near<>+32(SB)/8, $0x0504050405040504
DATA near<>+40(SB)/8, $0x0504050405040504
DATA near<>+48(SB)/8, $0x0403040304030403
DATA near<>+56(SB)/8, $0x0403040304030403
DATA near<>+64(SB)/8, $0x0302030203020302
DATA near<>+72(SB)/8, $0x0302030203020302
DATA near<>+80(SB)/8, $0x0201020102010201
DATA near<>+88(SB)/8, $0x0201020102010201
DATA near<>+96(SB)/8, $0x0100010001000100
DATA near<>+104(SB)/8, $0x0100010001000100
DATA near<>+112(SB)/8, $0x0080008000800080
DATA near<>+120(SB)/8, $0x0080008000800080
GLOBL near<>(SB), RODATA|NOPTR, $128

// Factors that move pixel x-1 to the highest bit.
DATA move1<>+0(SB)/8, $0x0008000400020001
DATA move1<>+8(SB)/8, $0x0080004000200010
GLOBL move1<>(SB), RODATA|NOPTR, $16

DATA mask0<>+0(SB)/4, $0x1c001c00
GLOBL mask0<>(SB), RODATA|NOPTR, $4
DATA mask1<>+0(SB)/4, $0x03800380
GLOBL mask1<>(SB), RODATA|NOPTR, $4
DATA mask2<>+0(SB)/4, $0x00700070
GLOBL mask2<>(SB), RODATA|NOPTR, $4

// func surroundAVX2(lines *uint64, above *uint16, w, rows int)
TEXT ·surroundAVX2(SB), NOSPLIT, $0-32
	MOVQ           lines+0(FP), SI
	MOVQ           above+8(FP), DI
	MOVQ           w+16(FP), R8
	MOVQ           rows+24(FP), CX
	LEAQ           near<>(SB), R9
	VBROADCASTI128 move1<>(SB), Y7
	VPBROADCASTD   mask0<>(SB), Y8
	VPBROADCASTD   mask1<>(SB), Y9
	VPBROADCASTD   mask2<>(SB), Y10

row:
	VPBROADCASTQ (SI), Y0
	VPBROADCASTQ 8(SI), Y1
	VPBROADCASTQ 16(SI), Y2
	ADDQ         $8, SI
	XORL         AX, AX

part:
	VMOVDQU (R9)(AX*2), Y6
	VPSHUFB Y6, Y0, Y3
	VPSHUFB Y6, Y1, Y4
	VPSHUFB Y6, Y2, Y5
	VPMULLW Y7, Y3, Y3
	VPMULLW Y7, Y4, Y4
	VPMULLW Y7, Y5, Y5
	VPSRLW  $3, Y3, Y3
	VPSRLW  $6, Y4, Y4
	VPSRLW  $9, Y5, Y5
	VPAND   Y8, Y3, Y3
	VPAND   Y9, Y4, Y4
	VPAND   Y10, Y5, Y5
	VPOR    Y3, Y4, Y4
	VPOR    Y4, Y5, Y5
	VMOVDQU Y5, (DI)(AX*2)
	ADDQ    $16, AX
	CMPQ    AX, R8
	JLT     part
	MOVW    $const_refineNothing, (DI)(R8*2)
	LEAQ    2(DI)(R8*2), DI
	DECQ    CX
	JNZ     row
	VZEROUPPER
	RET
