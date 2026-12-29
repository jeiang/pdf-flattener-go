//go:build !purego

#include "go_asm.h"
#include "textflag.h"

// interleave puts 64 bytes where unpacking them to words gives the first 32 as the lower and
// the upper halves of 16 double words, and the others likewise.
DATA interleave<>+0(SB)/8, $0x1303120211011000
DATA interleave<>+8(SB)/8, $0x3323322231213020
DATA interleave<>+16(SB)/8, $0x1707160615051404
DATA interleave<>+24(SB)/8, $0x3727362635253424
DATA interleave<>+32(SB)/8, $0x1b0b1a0a19091808
DATA interleave<>+40(SB)/8, $0x3b2b3a2a39293828
DATA interleave<>+48(SB)/8, $0x1f0f1e0e1d0d1c0c
DATA interleave<>+56(SB)/8, $0x3f2f3e2e3d2d3c2c
GLOBL interleave<>(SB), RODATA|NOPTR, $64

// evenWords takes the lower halves of 32 double words in the same order.
DATA evenWords<>+0(SB)/8, $0x0022000200200000
DATA evenWords<>+8(SB)/8, $0x0026000600240004
DATA evenWords<>+16(SB)/8, $0x002a000a00280008
DATA evenWords<>+24(SB)/8, $0x002e000e002c000c
DATA evenWords<>+32(SB)/8, $0x0032001200300010
DATA evenWords<>+40(SB)/8, $0x0036001600340014
DATA evenWords<>+48(SB)/8, $0x003a001a00380018
DATA evenWords<>+56(SB)/8, $0x003e001e003c001c
GLOBL evenWords<>(SB), RODATA|NOPTR, $64

DATA evenBytes<>+0(SB)/8, $0x0e0c0a0806040200
DATA evenBytes<>+8(SB)/8, $0x1e1c1a1816141210
DATA evenBytes<>+16(SB)/8, $0x2e2c2a2826242220
DATA evenBytes<>+24(SB)/8, $0x3e3c3a3836343230
DATA evenBytes<>+32(SB)/8, $0x4e4c4a4846444240
DATA evenBytes<>+40(SB)/8, $0x5e5c5a5856545250
DATA evenBytes<>+48(SB)/8, $0x6e6c6a6866646260
DATA evenBytes<>+56(SB)/8, $0x7e7c7a7876747270
GLOBL evenBytes<>(SB), RODATA|NOPTR, $64

// before takes the lowest bytes of all quad words before each one, and otherwise zeros.
DATA before<>+0(SB)/8, $0x0707070707070707
DATA before<>+8(SB)/8, $0x0707070707070700
DATA before<>+16(SB)/8, $0x0707070707070800
DATA before<>+24(SB)/8, $0x0707070707100800
DATA before<>+32(SB)/8, $0x0707070718100800
DATA before<>+40(SB)/8, $0x0707072018100800
DATA before<>+48(SB)/8, $0x0707282018100800
DATA before<>+56(SB)/8, $0x0730282018100800
GLOBL before<>(SB), RODATA|NOPTR, $64

DATA limits<>+0(SB)/8, $63
DATA limits<>+8(SB)/8, $56
DATA limits<>+16(SB)/8, $(1<<const_packedBits-1)
GLOBL limits<>(SB), RODATA|NOPTR, $24

// lowWords takes the lower halves of 32 double words where unpacking gives the first 16 of
// them and then the others, both in order.
DATA lowWords<>+0(SB)/8, $0x0006000400020000
DATA lowWords<>+8(SB)/8, $0x0026002400220020
DATA lowWords<>+16(SB)/8, $0x000e000c000a0008
DATA lowWords<>+24(SB)/8, $0x002e002c002a0028
DATA lowWords<>+32(SB)/8, $0x0016001400120010
DATA lowWords<>+40(SB)/8, $0x0036003400320030
DATA lowWords<>+48(SB)/8, $0x001e001c001a0018
DATA lowWords<>+56(SB)/8, $0x003e003c003a0038
GLOBL lowWords<>(SB), RODATA|NOPTR, $64

// TABLES splits the codes for 64 values from I on into tables of bytes.
#define TABLES(I) \
	VMOVDQU64 (sparseEncoder_codes+codebook_bits+2*I)(R12), Z2          \
	VMOVDQA64 Z0, Z3                                     \
	VPERMI2B  (sparseEncoder_codes+codebook_bits+2*I+64)(R12), Z2, Z3   \
	VMOVDQA64 Z3, I(BX)                                  \
	VMOVDQA64 Z1, Z3                                     \
	VPERMI2B  (sparseEncoder_codes+codebook_bits+2*I+64)(R12), Z2, Z3   \
	VMOVDQA64 Z3, (256+I)(BX)                            \
	VMOVDQU64 (sparseEncoder_codes+codebook_lens+I)(R12), Z3        \
	VMOVDQA64 Z3, (512+I)(BX)

// LOOKUP sets OUT to what the table at TAB has for the bytes in Z0. K4 tells which of them
// are above 127, K5 which are not.
#define LOOKUP(TAB, OUT) \
	VMOVDQA64 Z0, OUT                     \
	VMOVDQA64 (TAB+128)(BX), Z4           \
	VPERMI2B  (TAB+192)(BX), Z4, K4, OUT  \
	VMOVDQA64 TAB(BX), Z5                 \
	VPERMI2B  (TAB+64)(BX), Z5, K5, OUT

// SUMS adds the products of 32 values, half of those in Z0, and their positions, from which
// it takes Z3.
#define SUMS(I, HALF) \
	VMOVDQU32 (4*I)(R13), Z1           \
	VMOVDQU64 evenWords<>(SB), Z2      \
	VPERMI2W  (4*I+64)(R13), Z1, Z2    \
	VPSUBW    Z3, Z2, Z2               \
	HALF      Z31, Z0, Z1              \
	VPMADDWD  Z1, Z2, Z2               \
	VPADDD    Z2, Z30, Z30

// WAYS sets G to the ways to 16 bytes from number I on.
#define WAYS(I, G) \
	VMOVDQU32 (4*I)(R13), G     \
	VPSUBD    (4*I-4)(R13), G, G

// NEAR sets E to the codes for the ways in G, and F to those in H, where they are below 64.
#define NEAR(G, E, H, F) \
	VMOVDQA64 G, E                                       \
	VMOVDQA64 H, F                                       \
	VPTESTMD  Z10, G, K1                                 \
	VPTESTMD  Z10, H, K2                                 \
	KNOTW     K1, K3                                     \
	KNOTW     K2, K4                                     \
	VPERMI2D  (sparseEncoder_packed+192)(R12), Z9, K1, E \
	VPERMI2D  (sparseEncoder_packed+192)(R12), Z9, K2, F \
	VPERMI2D  (sparseEncoder_packed+64)(R12), Z11, K3, E \
	VPERMI2D  (sparseEncoder_packed+64)(R12), Z11, K4, F

// FAR sets E where they are above. To gather 8 codes takes less than half of the time that
// 16 do, and there are seldom more.
#define FAR(G, E, FEW, NONE) \
	VPCMPUD.BCST  $6, limits<>+0(SB), G, K1               \
	KORTESTW      K1, K1                                  \
	JEQ           NONE                                    \
	VPMINUD.BCST  sparseEncoder_over(R12), G, G           \
	VPCOMPRESSD.Z G, K1, Z0                               \
	KXNORW        K2, K2, K2                              \
	VPGATHERDD    sparseEncoder_packed(R12)(Y0*4), K2, Y1 \
	KMOVW         K1, AX                                  \
	POPCNTL       AX, AX                                  \
	CMPL          AX, $8                                  \
	JLE           FEW                                     \
	VEXTRACTI64X4 $1, Z0, Y0                              \
	KXNORW        K2, K2, K2                              \
	VPGATHERDD    sparseEncoder_packed(R12)(Y0*4), K2, Y2 \
	VINSERTI64X4  $1, Y2, Z1, Z1                          \
FEW:                                                          \
	VPEXPANDD     Z1, K1, E                               \
NONE:

// PACK writes the 8 pairs in C, whose sizes are in N and the sums of those before each in P.
// It moves each pair to its place in a byte, fills that up with the end of the one before,
// and leaves out the bytes behind the last full one. As a pair has 4 bits at least, a byte
// has bits of no more than two before.
#define PACK(C, N, P) \
	VPADDQ      Z14, P, P      \
	VPANDQ      Z15, P, P      \
	VPSLLVQ     P, C, C        \
	VPADDQ      N, P, N        \
	VPERMQ      N, Z15, Z14    \
	VPANDNQ     N, Z15, N      \
	VPSRLVQ     N, C, Z0       \
	VALIGNQ     $7, Z8, Z0, Z0 \
	VPORQ       C, Z0, Z0      \
	VPSRLVQ     N, Z0, Z0      \
	VALIGNQ     $7, Z8, Z0, Z1 \
	VMOVDQA64   Z0, Z8         \
	VPORQ       Z1, C, C       \
	VPSLLVQ     N, Z12, N      \
	VPTESTNMB   N, N, K5       \
	VPCOMPRESSB C, K5, C       \
	VMOVDQU64   C, (DI)        \
	KMOVQ       K5, AX         \
	POPCNTQ     AX, AX         \
	ADDQ        AX, DI

#define FLUSH \
	MOVQ  R8, (DI)   \
	MOVL  R9, AX     \
	SHRL  $3, AX     \
	ADDQ  AX, DI     \
	MOVL  R9, AX     \
	ANDL  $-8, AX    \
	SHRXQ AX, R8, R8 \
	ANDL  $7, R9

// func writeAVX512(s *sparseEncoder, out unsafe.Pointer, pos *uint32, val *uint8, blocks int) (size, done int)
//
//	R8, R9   bits and their number, where bytes are written one by one
//	Z8, Z14  otherwise, in the last place and in the lowest 3 bits
//	R12      s
//	R13, R14 positions and values of the current block
//	BX       tables with the lower and upper halves and the sizes of the codes for all values
//	CX       blocks left
//	Z28      sum of the values, Z29 and Z30 those of their products
TEXT ·writeAVX512(SB), NOSPLIT, $0-56
	MOVQ         s+0(FP), R12
	MOVQ         out+8(FP), DI
	MOVQ         pos+16(FP), R13
	MOVQ         val+24(FP), R14
	MOVQ         blocks+32(FP), CX
	MOVQ         sparseEncoder_buf(R12), R8
	MOVQ         sparseEncoder_n(R12), R9
	LEAQ         (sparseEncoder_tables+63)(R12), BX
	ANDQ         $-64, BX
	VMOVDQU64    evenBytes<>(SB), Z0
	VPTERNLOGD   $0xff, Z12, Z12, Z12
	VPSUBB       Z12, Z0, Z1
	TABLES(0)
	TABLES(64)
	TABLES(128)
	TABLES(192)
	VPXORD       Z28, Z28, Z28
	VPXORD       Z29, Z29, Z29
	VPXORD       Z30, Z30, Z30
	VPXORD       Z31, Z31, Z31
	VMOVDQU64    before<>(SB), Z13
	VPSRLQ       $61, Z12, Z15
	VPBROADCASTQ R9, Z14
	VPBROADCASTQ R8, Z8
	MOVL         $32, AX
	VPBROADCASTD AX, Z10
	VMOVDQU64    (sparseEncoder_packed+0)(R12), Z11
	VMOVDQU64    (sparseEncoder_packed+128)(R12), Z9
	MOVL         $0x55555555, AX
	KMOVD        AX, K7
	PCALIGN      $64

block:
	// Take the positions as 16 bits, counted from the middle of what those can reach.
	MOVL         (R13), AX
	MOVL         252(R13), DX
	SUBL         AX, DX
	CMPL         DX, $0xffff
	JHI          out
	ADDL         $0x8000, AX
	VPBROADCASTD AX, Z2
	VPBROADCASTW AX, Z3
	VMOVDQU64    (R14), Z0
	VPSADBW      Z31, Z0, Z1
	VPADDQ       Z1, Z28, Z28
	VPMULUDQ     Z2, Z1, Z1
	VPADDQ       Z1, Z29, Z29
	VMOVDQU64    interleave<>(SB), Z1
	VPERMB       Z0, Z1, Z0
	SUMS(0, VPUNPCKLBW)
	SUMS(32, VPUNPCKHBW)

	// Z4 and Z5 are the codes for the values, Z6 and Z7 their sizes, both as words.
	WAYS(0, Z16)
	WAYS(16, Z17)
	WAYS(32, Z18)
	WAYS(48, Z19)
	VPMOVB2M     Z0, K4
	KNOTQ        K4, K5
	LOOKUP(0, Z1)
	LOOKUP(256, Z2)
	LOOKUP(512, Z3)
	VPUNPCKLBW   Z2, Z1, Z4
	VPUNPCKHBW   Z2, Z1, Z5
	VPUNPCKLBW   Z31, Z3, Z6
	VPUNPCKHBW   Z31, Z3, Z7

	// Z20 to Z23 are the codes for the ways, Z24 to Z27 the sizes.
	NEAR(Z16, Z20, Z17, Z21)
	NEAR(Z18, Z22, Z19, Z23)
	FAR(Z16, Z20, few0, none0)
	FAR(Z17, Z21, few16, none16)
	FAR(Z18, Z22, few32, none32)
	FAR(Z19, Z23, few48, none48)
	VPSRLD       $const_packedBits, Z20, Z24
	VPSRLD       $const_packedBits, Z21, Z25
	VPSRLD       $const_packedBits, Z22, Z26
	VPSRLD       $const_packedBits, Z23, Z27

	// Add those for the values.
	VMOVDQU16.Z  Z4, K7, Z0
	VPSRLD       $16, Z4, Z1
	VMOVDQU16.Z  Z5, K7, Z2
	VPSRLD       $16, Z5, Z3
	VPSLLVD      Z24, Z0, Z0
	VPSLLVD      Z25, Z1, Z1
	VPSLLVD      Z26, Z2, Z2
	VPSLLVD      Z27, Z3, Z3
	VPADDW       Z6, Z24, K7, Z24
	VPSRLD       $16, Z6, Z6
	VPADDW       Z7, Z26, K7, Z26
	VPSRLD       $16, Z7, Z7
	VPADDD       Z6, Z25, Z25
	VPADDD       Z7, Z27, Z27
	VPTERNLOGD.BCST $0xec, limits<>+16(SB), Z0, Z20
	VPTERNLOGD.BCST $0xec, limits<>+16(SB), Z1, Z21
	VPTERNLOGD.BCST $0xec, limits<>+16(SB), Z2, Z22
	VPTERNLOGD.BCST $0xec, limits<>+16(SB), Z3, Z23

	// Join pairs. A size above 32, or 56 for a pair, sets a bit in K1 to K4.
	VPSUBD.Z     Z24, Z10, K7, Z0
	VPSUBD.Z     Z25, Z10, K7, Z1
	VPSUBD.Z     Z26, Z10, K7, Z2
	VPSUBD.Z     Z27, Z10, K7, Z3
	VPSLLVD      Z0, Z20, Z20
	VPSLLVD      Z1, Z21, Z21
	VPSLLVD      Z2, Z22, Z22
	VPSLLVD      Z3, Z23, Z23
	VPSRLVQ      Z0, Z20, Z20
	VPSRLVQ      Z1, Z21, Z21
	VPSRLVQ      Z2, Z22, Z22
	VPSRLVQ      Z3, Z23, Z23
	VPCMPUD      $6, Z10, Z24, K1
	VPCMPUD      $6, Z10, Z25, K2
	VPCMPUD      $6, Z10, Z26, K3
	VPCMPUD      $6, Z10, Z27, K4
	VPSADBW      Z31, Z24, Z24
	VPSADBW      Z31, Z25, Z25
	VPSADBW      Z31, Z26, Z26
	VPSADBW      Z31, Z27, Z27
	VPCMPUQ.BCST $6, limits<>+8(SB), Z24, K5
	KORW         K5, K1, K1
	VPCMPUQ.BCST $6, limits<>+8(SB), Z25, K6
	KORW         K6, K2, K2
	VPCMPUQ.BCST $6, limits<>+8(SB), Z26, K5
	KORW         K5, K3, K3
	VPCMPUQ.BCST $6, limits<>+8(SB), Z27, K6
	KORW         K6, K4, K4

	VPERMB       Z24, Z13, Z16
	VPERMB       Z25, Z13, Z17
	VPERMB       Z26, Z13, Z18
	VPERMB       Z27, Z13, Z19
	VPSADBW      Z31, Z16, Z16
	VPSADBW      Z31, Z17, Z17
	VPSADBW      Z31, Z18, Z18
	VPSADBW      Z31, Z19, Z19
	KORTESTW K1, K1
	JNE      long0
	PACK(Z20, Z24, Z16)

after16:
	KORTESTW K2, K2
	JNE      long16
	PACK(Z21, Z25, Z17)

after32:
	KORTESTW K3, K3
	JNE      long32
	PACK(Z22, Z26, Z18)

after48:
	KORTESTW K4, K4
	JNE      long48
	PACK(Z23, Z27, Z19)

after64:
	ADDQ $256, R13
	ADDQ $64, R14
	DECQ CX
	JNE  block

out:
	VMOVQ         X14, R9
	ANDL          $7, R9
	VEXTRACTI64X2 $3, Z8, X0
	VPEXTRQ       $1, X0, R8
	MOVL          -4(R13), AX
	MOVQ          AX, sparseEncoder_last(R12)
	MOVQ          R8, sparseEncoder_buf(R12)
	MOVQ          R9, sparseEncoder_n(R12)
	SUBQ          out+8(FP), DI
	MOVQ          DI, size+40(FP)
	MOVQ          blocks+32(FP), AX
	SUBQ          CX, AX
	MOVQ          AX, done+48(FP)
	VPMOVSXDQ     Y30, Z0
	VEXTRACTI64X4 $1, Z30, Y1
	VPMOVSXDQ     Y1, Z1
	VPADDQ        Z0, Z29, Z29
	VPADDQ        Z1, Z29, Z29
	VPUNPCKLQDQ   Z29, Z28, Z0
	VPUNPCKHQDQ   Z29, Z28, Z1
	VPADDQ        Z1, Z0, Z0
	VEXTRACTI64X4 $1, Z0, Y1
	VPADDQ        Y1, Y0, Y0
	VEXTRACTI128  $1, Y0, X1
	VPADDQ        X1, X0, X0
	VMOVQ         X0, AX
	ADDQ          AX, sparseEncoder_sum(R12)
	VPEXTRQ       $1, X0, AX
	ADDQ          AX, sparseEncoder_weighted(R12)
	VZEROUPPER
	RET

	// One of 16 codes is long, so write them one by one.
long0:
	XORL R10, R10
	JMP  long

long16:
	MOVL $16, R10
	JMP  long

long32:
	MOVL $32, R10
	JMP  long

long48:
	MOVL $48, R10

long:
	VMOVQ         X14, R9
	ANDL          $7, R9
	VEXTRACTI64X2 $3, Z8, X0
	VPEXTRQ       $1, X0, R8

next:
	MOVL (R13)(R10*4), DX
	SUBL -4(R13)(R10*4), DX
	CMPQ DX, sparseEncoder_most(R12)
	JGT  far

near:
	MOVBLZX      (R14)(R10*1), AX
	MOVQ         sparseEncoder_skip(R12)(DX*8), SI
	MOVBLZX      sparseEncoder_skipBits(R12)(DX*1), DX
	MOVWLZX      (sparseEncoder_codes+codebook_bits)(R12)(AX*2), R11
	MOVBLZX      (sparseEncoder_codes+codebook_lens)(R12)(AX*1), AX
	SHLXQ        DX, R11, R11
	ORQ          R11, SI
	ADDL         AX, DX
	SHLXQ        R9, SI, SI
	ORQ          SI, R8
	ADDL         DX, R9
	FLUSH
	INCQ         R10
	TESTL        $15, R10
	JNE          next
	VPBROADCASTQ R9, Z14
	VPBROADCASTQ R8, Z8
	CMPL         R10, $32
	JLT          after16
	JEQ          after32
	CMPL         R10, $64
	JLT          after48
	JMP          after64

far:
	// Go part of the way.
	MOVQ    sparseEncoder_most(R12), AX
	SUBQ    AX, DX
	INCQ    DX
	MOVQ    sparseEncoder_skip(R12)(AX*8), SI
	MOVBLZX sparseEncoder_skipBits(R12)(AX*1), AX
	SHLXQ   R9, SI, SI
	ORQ     SI, R8
	ADDL    AX, R9
	FLUSH
	CMPQ    DX, sparseEncoder_most(R12)
	JGT     far
	JMP     near

// MARKED sets W to the codes of the 32 symbols from I on, each with a bit on top. K1 gets a
// bit for those with a single one, which PACK cannot do with.
#define MARKED(I, W) \
	VPMOVZXBW (codebook_lens+I)(BX), W       \
	VPCMPEQW  Z9, W, K2                      \
	KORD      K2, K1, K1                     \
	VPSLLVW   W, Z9, W                       \
	VPORQ     (codebook_bits+2*I)(BX), W, W

// EXTRA sets W to the numbers of bits behind these codes.
#define EXTRA(I, W) \
	VPMOVZXBW (codebook_all+I)(BX), W   \
	VPMOVZXBW (codebook_lens+I)(BX), Z0 \
	VPSUBW    Z0, W, W

// CODES sets W to the words of a table for the 64 symbols that Z1 names with its lowest bits.
#define CODES(A, B, W) \
	VMOVDQA64 Z1, W    \
	VPERMI2W  B, A, W

// PAIRS makes the codes for 16 tokens out of halves of their words: Z3 has codes with a bit
// on top, Z2 the extra bits, and Z4 how many. It joins pairs of codes to C with sizes in N.
#define PAIRS(HALF, C, N) \
	HALF       Z31, Z3, C      \
	HALF       Z31, Z2, Z5     \
	HALF       Z31, Z4, N      \
	VPLZCNTD   C, Z6           \
	VPSUBD     Z6, Z9, Z6      \
	VPADDD     Z12, Z5, Z5     \
	VPSLLVD    Z6, Z5, Z5      \
	VPADDD     Z5, C, C        \
	VPADDD     Z6, N, N        \
	VPSUBD.Z   N, Z10, K7, Z5  \
	VPSLLVD    Z5, C, C        \
	VPSRLVQ    Z5, C, C        \
	VPSADBW    Z31, N, N       \
	VPERMB     N, Z13, Z5      \
	VPSADBW    Z31, Z5, Z5

// func tokensAVX512(w *bitWriter, codes *codebook, tokens *token, groups int, out unsafe.Pointer) int
TEXT ·tokensAVX512(SB), NOSPLIT, $0-48
	MOVQ         w+0(FP), DX
	MOVQ         codes+8(FP), BX
	MOVQ         tokens+16(FP), SI
	MOVQ         groups+24(FP), CX
	MOVQ         out+32(FP), DI
	VPBROADCASTQ bitWriter_n(DX), Z14
	VPBROADCASTQ bitWriter_buf(DX), Z8
	VPXORD       Z31, Z31, Z31
	VPTERNLOGD   $0xff, Z12, Z12, Z12
	VPSRLW       $15, Z12, Z9
	KXORD        K1, K1, K1
	MARKED(0, Z16)
	MARKED(32, Z17)
	MARKED(64, Z18)
	MARKED(96, Z19)
	MARKED(128, Z20)
	MARKED(160, Z21)
	MARKED(192, Z22)
	MARKED(224, Z23)
	MARKED(256, Z24)
	MARKED(288, Z25)
	KORTESTD     K1, K1
	JNE          none
	EXTRA(256, Z26)
	EXTRA(288, Z27)
	VPSRLQ       $61, Z12, Z15
	VPSRLD       $27, Z12, Z9
	VPSUBD       Z12, Z9, Z10
	VMOVDQU64    before<>(SB), Z13
	VMOVDQU64    lowWords<>(SB), Z28
	VPSUBW       Z12, Z28, Z29
	MOVL         $0x55555555, AX
	KMOVD        AX, K7
	PCALIGN      $64

group:
	// Z1 are the symbols and Z2 the extra bits behind them. The highest three bits of a
	// symbol choose among the tables.
	VMOVDQU64  (SI), Z0
	VMOVDQA64  Z28, Z1
	VMOVDQA64  Z29, Z2
	VPERMI2W   64(SI), Z0, Z1
	VPERMI2W   64(SI), Z0, Z2
	VPSLLW     $9, Z1, Z3
	VPSLLW     $8, Z1, Z4
	VPSLLW     $7, Z1, Z5
	VPMOVW2M   Z3, K1
	VPMOVW2M   Z4, K2
	VPMOVW2M   Z5, K3
	CODES(Z16, Z17, Z3)
	CODES(Z18, Z19, Z4)
	CODES(Z20, Z21, Z5)
	CODES(Z22, Z23, Z6)
	VMOVDQU16  Z4, K1, Z3
	VMOVDQU16  Z6, K1, Z5
	VMOVDQU16  Z5, K2, Z3
	CODES(Z24, Z25, Z6)
	VMOVDQU16  Z6, K3, Z3
	VPERMI2W.Z Z27, Z26, K3, Z1
	VMOVDQA64  Z1, Z4

	PAIRS(VPUNPCKLWD, Z7, Z11)
	PACK(Z7, Z11, Z5)
	PAIRS(VPUNPCKHWD, Z7, Z11)
	PACK(Z7, Z11, Z5)
	ADDQ $128, SI
	DECQ CX
	JNE  group

	VMOVQ         X14, R9
	ANDL          $7, R9
	VEXTRACTI64X2 $3, Z8, X0
	VPEXTRQ       $1, X0, R8
	MOVQ          R8, bitWriter_buf(DX)
	MOVQ          R9, bitWriter_n(DX)
	SUBQ          out+32(FP), DI
	MOVQ          DI, ret+40(FP)
	VZEROUPPER
	RET

none:
	MOVQ $0, ret+40(FP)
	VZEROUPPER
	RET

// There are four counters for everything, which take turns, as adding to one that was just
// written has to wait. Those for ways come first, then those for bytes.
#define WAYCOUNT ((const_maxSkip+64)*2)

// WAYS4 counts the four words in R.
#define WAYS4(R) \
	MOVWLZX R, BX                     \
	SHRQ    $16, R                    \
	INCW    (R8)(BX*2)                \
	MOVWLZX R, BX                     \
	SHRQ    $16, R                    \
	INCW    WAYCOUNT(R8)(BX*2)        \
	MOVWLZX R, BX                     \
	SHRQ    $16, R                    \
	INCW    (2*WAYCOUNT)(R8)(BX*2)    \
	INCW    (3*WAYCOUNT)(R8)(R*2)

// BYTES8 counts the eight bytes in AX.
#define BYTES8 \
	MOVBLZX AL, BX          \
	MOVBLZX AH, DX          \
	SHRQ    $16, AX         \
	INCW    (R9)(BX*2)      \
	INCW    512(R9)(DX*2)   \
	MOVBLZX AL, BX          \
	MOVBLZX AH, DX          \
	SHRQ    $16, AX         \
	INCW    1024(R9)(BX*2)  \
	INCW    1536(R9)(DX*2)  \
	MOVBLZX AL, BX          \
	MOVBLZX AH, DX          \
	SHRQ    $16, AX         \
	INCW    (R9)(BX*2)      \
	INCW    512(R9)(DX*2)   \
	MOVBLZX AL, BX          \
	SHRQ    $8, AX          \
	INCW    1024(R9)(BX*2)  \
	INCW    1536(R9)(AX*2)

// GATHER adds 32 counters of each kind at R, which are SIZE apart, to those at DI, and
// clears them.
#define GATHER(R, SIZE) \
	VMOVDQU64     (R), Z0            \
	VPADDW        SIZE(R), Z0, Z0     \
	VPADDW        (2*SIZE)(R), Z0, Z0 \
	VPADDW        (3*SIZE)(R), Z0, Z0 \
	VMOVDQU64     Z31, (R)            \
	VMOVDQU64     Z31, SIZE(R)        \
	VMOVDQU64     Z31, (2*SIZE)(R)    \
	VMOVDQU64     Z31, (3*SIZE)(R)    \
	VPMOVZXWD     Y0, Z1              \
	VEXTRACTI64X4 $1, Z0, Y0          \
	VPMOVZXWD     Y0, Z0              \
	VPADDD        (DI), Z1, Z1        \
	VPADDD        64(DI), Z0, Z0      \
	VMOVDQU64     Z1, (DI)            \
	VMOVDQU64     Z0, 64(DI)          \
	ADDQ          $64, R              \
	ADDQ          $128, DI

// func tallyAVX512(s *sparseEncoder, freq *[allNine]uint32, pos *uint32, val *uint8, step, runs, width int)
TEXT ·tallyAVX512(SB), NOSPLIT, $0-56
	MOVQ         s+0(FP), R8
	MOVQ         pos+16(FP), SI
	MOVQ         val+24(FP), DI
	MOVQ         step+32(FP), R10
	MOVQ         runs+40(FP), CX
	MOVQ         width+48(FP), AX
	ADDQ         $sparseEncoder_tally, R8
	LEAQ         (4*WAYCOUNT)(R8), R9
	INCL         AX
	VPBROADCASTD AX, Z3
	VPXORD       Z31, Z31, Z31

run:
	VMOVDQU32     4(SI), Z0
	VMOVDQU32     68(SI), Z1
	VPSUBD        (SI), Z0, Z0
	VPSUBD        64(SI), Z1, Z1
	VPMINUD       Z3, Z0, Z0
	VPMINUD       Z3, Z1, Z1
	VPACKUSDW     Z1, Z0, Z0
	VMOVQ         X0, AX
	VPEXTRQ       $1, X0, DX
	WAYS4(AX)
	WAYS4(DX)
	VEXTRACTI128  $1, Y0, X1
	VMOVQ         X1, AX
	VPEXTRQ       $1, X1, DX
	WAYS4(AX)
	WAYS4(DX)
	VEXTRACTI64X4 $1, Z0, Y0
	VMOVQ         X0, AX
	VPEXTRQ       $1, X0, DX
	WAYS4(AX)
	WAYS4(DX)
	VEXTRACTI128  $1, Y0, X1
	VMOVQ         X1, AX
	VPEXTRQ       $1, X1, DX
	WAYS4(AX)
	WAYS4(DX)
	MOVQ          (DI), AX
	BYTES8
	MOVQ          8(DI), AX
	BYTES8
	MOVQ          16(DI), AX
	BYTES8
	MOVQ          24(DI), AX
	BYTES8
	LEAQ          (SI)(R10*4), SI
	ADDQ          R10, DI
	DECQ          CX
	JNE           run

	MOVQ freq+8(FP), DI
	LEAQ 512(R9), AX

bytes:
	GATHER(R9, 512)
	CMPQ R9, AX
	JNE  bytes
	MOVQ s+0(FP), DI
	ADDQ $sparseEncoder_freq, DI
	MOVQ width+48(FP), CX
	INCQ CX

ways:
	GATHER(R8, WAYCOUNT)
	SUBQ $32, CX
	JGE  ways
	VZEROUPPER
	RET
