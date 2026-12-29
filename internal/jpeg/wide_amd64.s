//go:build !purego

#include "textflag.h"

// 0.707106781
DATA half<>+0(SB)/4, $0x3f3504f3
DATA half<>+4(SB)/4, $0x3f3504f3
DATA half<>+8(SB)/4, $0x3f3504f3
DATA half<>+12(SB)/4, $0x3f3504f3
DATA half<>+16(SB)/4, $0x3f3504f3
DATA half<>+20(SB)/4, $0x3f3504f3
DATA half<>+24(SB)/4, $0x3f3504f3
DATA half<>+28(SB)/4, $0x3f3504f3
GLOBL half<>(SB), RODATA|NOPTR, $32

// 0.382683433
DATA low<>+0(SB)/4, $0x3ec3ef15
DATA low<>+4(SB)/4, $0x3ec3ef15
DATA low<>+8(SB)/4, $0x3ec3ef15
DATA low<>+12(SB)/4, $0x3ec3ef15
DATA low<>+16(SB)/4, $0x3ec3ef15
DATA low<>+20(SB)/4, $0x3ec3ef15
DATA low<>+24(SB)/4, $0x3ec3ef15
DATA low<>+28(SB)/4, $0x3ec3ef15
GLOBL low<>(SB), RODATA|NOPTR, $32

// 0.5411961
DATA mid<>+0(SB)/4, $0x3f0a8bd4
DATA mid<>+4(SB)/4, $0x3f0a8bd4
DATA mid<>+8(SB)/4, $0x3f0a8bd4
DATA mid<>+12(SB)/4, $0x3f0a8bd4
DATA mid<>+16(SB)/4, $0x3f0a8bd4
DATA mid<>+20(SB)/4, $0x3f0a8bd4
DATA mid<>+24(SB)/4, $0x3f0a8bd4
DATA mid<>+28(SB)/4, $0x3f0a8bd4
GLOBL mid<>(SB), RODATA|NOPTR, $32

// 1.306562965
DATA high<>+0(SB)/4, $0x3fa73d75
DATA high<>+4(SB)/4, $0x3fa73d75
DATA high<>+8(SB)/4, $0x3fa73d75
DATA high<>+12(SB)/4, $0x3fa73d75
DATA high<>+16(SB)/4, $0x3fa73d75
DATA high<>+20(SB)/4, $0x3fa73d75
DATA high<>+24(SB)/4, $0x3fa73d75
DATA high<>+28(SB)/4, $0x3fa73d75
GLOBL high<>(SB), RODATA|NOPTR, $32

// 1023
DATA top<>+0(SB)/4, $0x447fc000
DATA top<>+4(SB)/4, $0x447fc000
DATA top<>+8(SB)/4, $0x447fc000
DATA top<>+12(SB)/4, $0x447fc000
DATA top<>+16(SB)/4, $0x447fc000
DATA top<>+20(SB)/4, $0x447fc000
DATA top<>+24(SB)/4, $0x447fc000
DATA top<>+28(SB)/4, $0x447fc000
GLOBL top<>(SB), RODATA|NOPTR, $32

// -1023
DATA bottom<>+0(SB)/4, $0xc47fc000
DATA bottom<>+4(SB)/4, $0xc47fc000
DATA bottom<>+8(SB)/4, $0xc47fc000
DATA bottom<>+12(SB)/4, $0xc47fc000
DATA bottom<>+16(SB)/4, $0xc47fc000
DATA bottom<>+20(SB)/4, $0xc47fc000
DATA bottom<>+24(SB)/4, $0xc47fc000
DATA bottom<>+28(SB)/4, $0xc47fc000
GLOBL bottom<>(SB), RODATA|NOPTR, $32

DATA order<>+0(SB)/4, $0
DATA order<>+4(SB)/4, $4
DATA order<>+8(SB)/4, $1
DATA order<>+12(SB)/4, $5
DATA order<>+16(SB)/4, $2
DATA order<>+20(SB)/4, $6
DATA order<>+24(SB)/4, $3
DATA order<>+28(SB)/4, $7
GLOBL order<>(SB), RODATA|NOPTR, $32

// BUTTERFLY is the function of that name in dct.go, on Y0 to Y7.
#define BUTTERFLY \
	VSUBPS Y7, Y0, Y8           \
	VADDPS Y7, Y0, Y0           \
	VSUBPS Y6, Y1, Y9           \
	VADDPS Y6, Y1, Y1           \
	VSUBPS Y5, Y2, Y10          \
	VADDPS Y5, Y2, Y2           \
	VSUBPS Y4, Y3, Y11          \
	VADDPS Y4, Y3, Y3           \
	VSUBPS Y3, Y0, Y12          \
	VADDPS Y3, Y0, Y0           \
	VSUBPS Y2, Y1, Y13          \
	VADDPS Y2, Y1, Y1           \
	VSUBPS Y1, Y0, Y4           \
	VADDPS Y1, Y0, Y0           \
	VADDPS Y12, Y13, Y13        \
	VMULPS half<>(SB), Y13, Y13 \
	VSUBPS Y13, Y12, Y6         \
	VADDPS Y13, Y12, Y2         \
	VADDPS Y10, Y11, Y11        \
	VADDPS Y9, Y10, Y10         \
	VADDPS Y8, Y9, Y9           \
	VSUBPS Y9, Y11, Y12         \
	VMULPS low<>(SB), Y12, Y12  \
	VMULPS mid<>(SB), Y11, Y11  \
	VADDPS Y12, Y11, Y11        \
	VMULPS high<>(SB), Y9, Y9   \
	VADDPS Y12, Y9, Y9          \
	VMULPS half<>(SB), Y10, Y10 \
	VADDPS Y10, Y8, Y12         \
	VSUBPS Y10, Y8, Y13         \
	VADDPS Y9, Y12, Y1          \
	VSUBPS Y9, Y12, Y7          \
	VSUBPS Y11, Y13, Y3         \
	VADDPS Y11, Y13, Y5

// QUANTIZE scales and rounds the rows a and b to 16 bits, in a, with the halves of
// both lanes taking turns.
#define QUANTIZE(at, a, b) \
	VMULPS    at+0(DX), a, a  \
	VMULPS    at+32(DX), b, b \
	VMINPS    Y14, a, a       \
	VMINPS    Y14, b, b       \
	VMAXPS    Y15, a, a       \
	VMAXPS    Y15, b, b       \
	VCVTPS2DQ a, a            \
	VCVTPS2DQ b, b            \
	VPACKSSDW b, a, a         \
	VPERMQ    $0xd8, a, b     \
	VMOVDQU   b, at/2(DI)

// func transformAVX2(dst *[64]int16, src *float32, stride int, scale *[64]float32) uint64
TEXT ·transformAVX2(SB), NOSPLIT, $0-40
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ stride+16(FP), CX
	MOVQ scale+24(FP), DX
	SHLQ $2, CX
	LEAQ (CX)(CX*2), R8
	LEAQ (SI)(CX*4), R9

	VMOVUPS (SI), Y0
	VMOVUPS (SI)(CX*1), Y1
	VMOVUPS (SI)(CX*2), Y2
	VMOVUPS (SI)(R8*1), Y3
	VMOVUPS (R9), Y4
	VMOVUPS (R9)(CX*1), Y5
	VMOVUPS (R9)(CX*2), Y6
	VMOVUPS (R9)(R8*1), Y7
	BUTTERFLY

	// Transpose.
	VUNPCKLPS Y1, Y0, Y8
	VUNPCKHPS Y1, Y0, Y9
	VUNPCKLPS Y3, Y2, Y10
	VUNPCKHPS Y3, Y2, Y11
	VUNPCKLPS Y5, Y4, Y12
	VUNPCKHPS Y5, Y4, Y13
	VUNPCKLPS Y7, Y6, Y14
	VUNPCKHPS Y7, Y6, Y15

	VSHUFPS $0x44, Y10, Y8, Y0
	VSHUFPS $0xee, Y10, Y8, Y1
	VSHUFPS $0x44, Y11, Y9, Y2
	VSHUFPS $0xee, Y11, Y9, Y3
	VSHUFPS $0x44, Y14, Y12, Y4
	VSHUFPS $0xee, Y14, Y12, Y5
	VSHUFPS $0x44, Y15, Y13, Y6
	VSHUFPS $0xee, Y15, Y13, Y7

	VPERM2F128 $0x20, Y4, Y0, Y8
	VPERM2F128 $0x31, Y4, Y0, Y4
	VPERM2F128 $0x20, Y5, Y1, Y9
	VPERM2F128 $0x31, Y5, Y1, Y5
	VPERM2F128 $0x20, Y6, Y2, Y10
	VPERM2F128 $0x31, Y6, Y2, Y6
	VPERM2F128 $0x20, Y7, Y3, Y11
	VPERM2F128 $0x31, Y7, Y3, Y7
	VMOVAPS    Y8, Y0
	VMOVAPS    Y9, Y1
	VMOVAPS    Y10, Y2
	VMOVAPS    Y11, Y3
	BUTTERFLY

	VMOVUPS top<>(SB), Y14
	VMOVUPS bottom<>(SB), Y15
	QUANTIZE(0, Y0, Y1)
	QUANTIZE(64, Y2, Y3)
	QUANTIZE(128, Y4, Y5)
	QUANTIZE(192, Y6, Y7)

	// Bytes keep whether a value is zero, since they saturate.
	VPXOR     Y15, Y15, Y15
	VMOVDQU   order<>(SB), Y14
	VPACKSSWB Y2, Y0, Y0
	VPACKSSWB Y6, Y4, Y4
	VPERMD    Y0, Y14, Y0
	VPERMD    Y4, Y14, Y4
	VPCMPEQB  Y15, Y0, Y0
	VPCMPEQB  Y15, Y4, Y4
	VPMOVMSKB Y0, AX
	VPMOVMSKB Y4, BX
	SHLQ      $32, BX
	ORQ       BX, AX
	NOTQ      AX
	MOVQ      AX, ret+32(FP)
	VZEROUPPER
	RET

// BUTTERFLY512 is the same on Z0 to Z7, with the factors in Z16 to Z19.
#define BUTTERFLY512 \
	VSUBPS Z7, Z0, Z8          \
	VADDPS Z7, Z0, Z0          \
	VSUBPS Z6, Z1, Z9          \
	VADDPS Z6, Z1, Z1          \
	VSUBPS Z5, Z2, Z10         \
	VADDPS Z5, Z2, Z2          \
	VSUBPS Z4, Z3, Z11         \
	VADDPS Z4, Z3, Z3          \
	VSUBPS Z3, Z0, Z12         \
	VADDPS Z3, Z0, Z0          \
	VSUBPS Z2, Z1, Z13         \
	VADDPS Z2, Z1, Z1          \
	VSUBPS Z1, Z0, Z4          \
	VADDPS Z1, Z0, Z0          \
	VADDPS Z12, Z13, Z13       \
	VMULPS Z16, Z13, Z13       \
	VSUBPS Z13, Z12, Z6        \
	VADDPS Z13, Z12, Z2        \
	VADDPS Z10, Z11, Z11       \
	VADDPS Z9, Z10, Z10        \
	VADDPS Z8, Z9, Z9          \
	VSUBPS Z9, Z11, Z12        \
	VMULPS Z17, Z12, Z12       \
	VMULPS Z18, Z11, Z11       \
	VADDPS Z12, Z11, Z11       \
	VMULPS Z19, Z9, Z9         \
	VADDPS Z12, Z9, Z9         \
	VMULPS Z16, Z10, Z10       \
	VADDPS Z10, Z8, Z12        \
	VSUBPS Z10, Z8, Z13        \
	VADDPS Z9, Z12, Z1         \
	VSUBPS Z9, Z12, Z7         \
	VSUBPS Z11, Z13, Z3        \
	VADDPS Z11, Z13, Z5

// The coefficients in zigzag order, by their places in the registers that hold a block.
DATA scan<>+0(SB)/8, $0x0002000100040000
DATA scan<>+8(SB)/8, $0x0011001400100005
DATA scan<>+16(SB)/8, $0x0007000800030006
DATA scan<>+24(SB)/8, $0x0024002000150012
DATA scan<>+32(SB)/8, $0x000c001300160021
DATA scan<>+40(SB)/8, $0x0018000d000a0009
DATA scan<>+48(SB)/8, $0x0030002500220017
DATA scan<>+56(SB)/8, $0x0023002600310034
DATA scan<>+64(SB)/8, $0x000b000e0019001c
DATA scan<>+72(SB)/8, $0x0028001d001a000f
DATA scan<>+80(SB)/8, $0x0036003500320027
DATA scan<>+88(SB)/8, $0x001e0029002c0033
DATA scan<>+96(SB)/8, $0x002d002a001f001b
DATA scan<>+104(SB)/8, $0x0039003c00370038
DATA scan<>+112(SB)/8, $0x003a002f002b002e
DATA scan<>+120(SB)/8, $0x003f003b003e003d
GLOBL scan<>(SB), RODATA|NOPTR, $128

// Places in half a block, times 16.
DATA places<>+0(SB)/8, $0x0030002000100000
DATA places<>+8(SB)/8, $0x0070006000500040
DATA places<>+16(SB)/8, $0x00b000a000900080
DATA places<>+24(SB)/8, $0x00f000e000d000c0
DATA places<>+32(SB)/8, $0x0130012001100100
DATA places<>+40(SB)/8, $0x0170016001500140
DATA places<>+48(SB)/8, $0x01b001a001900180
DATA places<>+56(SB)/8, $0x01f001e001d001c0
GLOBL places<>(SB), RODATA|NOPTR, $64

// The word before each, itself for the first.
DATA before<>+0(SB)/8, $0x0002000100000000
DATA before<>+8(SB)/8, $0x0006000500040003
DATA before<>+16(SB)/8, $0x000a000900080007
DATA before<>+24(SB)/8, $0x000e000d000c000b
DATA before<>+32(SB)/8, $0x001200110010000f
DATA before<>+40(SB)/8, $0x0016001500140013
DATA before<>+48(SB)/8, $0x001a001900180017
DATA before<>+56(SB)/8, $0x001e001d001c001b
GLOBL before<>(SB), RODATA|NOPTR, $64

// Bits in a number below 64, and in one times 64.
DATA short<>+0(SB)/8, $0x0303030302020100
DATA short<>+8(SB)/8, $0x0404040404040404
DATA short<>+16(SB)/8, $0x0505050505050505
DATA short<>+24(SB)/8, $0x0505050505050505
DATA short<>+32(SB)/8, $0x0606060606060606
DATA short<>+40(SB)/8, $0x0606060606060606
DATA short<>+48(SB)/8, $0x0606060606060606
DATA short<>+56(SB)/8, $0x0606060606060606
GLOBL short<>(SB), RODATA|NOPTR, $64

DATA long<>+0(SB)/8, $0x0909090908080700
DATA long<>+8(SB)/8, $0x0a0a0a0a0a0a0a0a
DATA long<>+16(SB)/8, $0x0b0b0b0b0b0b0b0b
DATA long<>+24(SB)/8, $0x0b0b0b0b0b0b0b0b
DATA long<>+32(SB)/8, $0x0c0c0c0c0c0c0c0c
DATA long<>+40(SB)/8, $0x0c0c0c0c0c0c0c0c
DATA long<>+48(SB)/8, $0x0c0c0c0c0c0c0c0c
DATA long<>+56(SB)/8, $0x0c0c0c0c0c0c0c0c
GLOBL long<>(SB), RODATA|NOPTR, $64

// Words of two registers in turn.
DATA turns<>+0(SB)/8, $0x0021000100200000
DATA turns<>+8(SB)/8, $0x0023000300220002
DATA turns<>+16(SB)/8, $0x0025000500240004
DATA turns<>+24(SB)/8, $0x0027000700260006
DATA turns<>+32(SB)/8, $0x0029000900280008
DATA turns<>+40(SB)/8, $0x002b000b002a000a
DATA turns<>+48(SB)/8, $0x002d000d002c000c
DATA turns<>+56(SB)/8, $0x002f000f002e000e
DATA turns<>+64(SB)/8, $0x0031001100300010
DATA turns<>+72(SB)/8, $0x0033001300320012
DATA turns<>+80(SB)/8, $0x0035001500340014
DATA turns<>+88(SB)/8, $0x0037001700360016
DATA turns<>+96(SB)/8, $0x0039001900380018
DATA turns<>+104(SB)/8, $0x003b001b003a001a
DATA turns<>+112(SB)/8, $0x003d001d003c001c
DATA turns<>+120(SB)/8, $0x003f001f003e001e
GLOBL turns<>(SB), RODATA|NOPTR, $128

// PACK turns the transforms A and B into words.
#define PACK(at, A, B) \
	VMULPS    at+0(DX), A, A   \
	VMULPS    at+64(DX), B, B  \
	VRANGEPS  $2, Z20, A, A    \
	VRANGEPS  $2, Z20, B, B    \
	VCVTPS2DQ A, A             \
	VCVTPS2DQ B, B             \
	VPACKSSDW B, A, A

// func pairsAVX512(dst *[64]int16, step int, src *float32, stride int, scale *[8][16]float32, n int, last uint32)
//
// Two blocks go through at once. A register holds the upper half of a row or column of the
// first, that of the second, and then both lower halves, once they are transposed.
//
// The first loop does the columns, the second one the rows. A single loop is slower, because
// its rounds are longer than what the processor looks ahead.
//
//	R13, R14 what is between the two, 512 bytes for each of up to PAIRS pairs, and its end
//	AX       where a loop is in there
#define PAIRS 4
TEXT ·pairsAVX512(SB), 0, $2112-52
	MOVQ         dst+0(FP), DI
	MOVQ         step+8(FP), BX
	MOVQ         src+16(FP), SI
	MOVQ         stride+24(FP), CX
	MOVQ         scale+32(FP), DX
	MOVQ         n+40(FP), R10
	MOVL         last+48(FP), R11
	SHLQ         $2, CX
	LEAQ         (CX)(CX*2), R8
	MOVL         $0xffff, R12
	VBROADCASTSS half<>(SB), Z16
	VBROADCASTSS low<>(SB), Z17
	VBROADCASTSS mid<>(SB), Z18
	VBROADCASTSS high<>(SB), Z19
	VBROADCASTSS top<>(SB), Z20
	VMOVDQU64    scan<>+0(SB), Z21
	VMOVDQU64    scan<>+64(SB), Z22
	LEAQ         between-2112(SP), R13
	ADDQ         $63, R13
	ANDQ         $~63, R13

part:
	MOVQ    $PAIRS, AX
	CMPQ    R10, AX
	CMOVQLT R10, AX
	SHLQ    $9, AX
	LEAQ    (R13)(AX*1), R14
	MOVQ    R13, AX
	PCALIGN $64

columns:
	CMPQ      R10, $1
	CMOVLEQ   R11, R12
	KMOVW     R12, K1
	LEAQ      (SI)(CX*4), R9
	VMOVUPS.Z (SI), K1, Z0
	VMOVUPS.Z (SI)(CX*1), K1, Z1
	VMOVUPS.Z (SI)(CX*2), K1, Z2
	VMOVUPS.Z (SI)(R8*1), K1, Z3
	VMOVUPS.Z (R9), K1, Z4
	VMOVUPS.Z (R9)(CX*1), K1, Z5
	VMOVUPS.Z (R9)(CX*2), K1, Z6
	VMOVUPS.Z (R9)(R8*1), K1, Z7
	BUTTERFLY512

	// Transpose.
	VUNPCKLPS  Z1, Z0, Z8
	VUNPCKHPS  Z1, Z0, Z9
	VUNPCKLPS  Z3, Z2, Z10
	VUNPCKHPS  Z3, Z2, Z11
	VUNPCKLPS  Z5, Z4, Z12
	VUNPCKHPS  Z5, Z4, Z13
	VUNPCKLPS  Z7, Z6, Z14
	VUNPCKHPS  Z7, Z6, Z15
	VSHUFPS    $0x44, Z10, Z8, Z23
	VSHUFPS    $0xee, Z10, Z8, Z24
	VSHUFPS    $0x44, Z11, Z9, Z25
	VSHUFPS    $0xee, Z11, Z9, Z26
	VSHUFPS    $0x44, Z14, Z12, Z27
	VSHUFPS    $0xee, Z14, Z12, Z28
	VSHUFPS    $0x44, Z15, Z13, Z29
	VSHUFPS    $0xee, Z15, Z13, Z30
	VSHUFF32X4 $0x88, Z27, Z23, Z0
	VSHUFF32X4 $0x88, Z28, Z24, Z1
	VSHUFF32X4 $0x88, Z29, Z25, Z2
	VSHUFF32X4 $0x88, Z30, Z26, Z3
	VSHUFF32X4 $0xdd, Z27, Z23, Z4
	VSHUFF32X4 $0xdd, Z28, Z24, Z5
	VSHUFF32X4 $0xdd, Z29, Z25, Z6
	VSHUFF32X4 $0xdd, Z30, Z26, Z7
	VMOVAPS    Z0, (AX)
	VMOVAPS    Z1, 64(AX)
	VMOVAPS    Z2, 128(AX)
	VMOVAPS    Z3, 192(AX)
	VMOVAPS    Z4, 256(AX)
	VMOVAPS    Z5, 320(AX)
	VMOVAPS    Z6, 384(AX)
	VMOVAPS    Z7, 448(AX)
	ADDQ       $512, AX
	ADDQ       $64, SI
	DECQ       R10
	CMPQ       AX, R14
	JNE        columns
	MOVQ       R13, AX
	PCALIGN    $64

rows:
	VMOVAPS (AX), Z0
	VMOVAPS 64(AX), Z1
	VMOVAPS 128(AX), Z2
	VMOVAPS 192(AX), Z3
	VMOVAPS 256(AX), Z4
	VMOVAPS 320(AX), Z5
	VMOVAPS 384(AX), Z6
	VMOVAPS 448(AX), Z7
	BUTTERFLY512

	PACK(0, Z0, Z1)
	PACK(128, Z2, Z3)
	PACK(256, Z4, Z5)
	PACK(384, Z6, Z7)
	VSHUFI64X2 $0x88, Z2, Z0, Z8
	VSHUFI64X2 $0x88, Z6, Z4, Z9
	VSHUFI64X2 $0xdd, Z2, Z0, Z10
	VSHUFI64X2 $0xdd, Z6, Z4, Z11
	VMOVDQA64  Z21, Z12
	VMOVDQA64  Z22, Z13
	VMOVDQA64  Z21, Z14
	VMOVDQA64  Z22, Z15
	VPERMI2W   Z9, Z8, Z12
	VPERMI2W   Z9, Z8, Z13
	VPERMI2W   Z11, Z10, Z14
	VPERMI2W   Z11, Z10, Z15
	VMOVDQU64  Z12, (DI)
	VMOVDQU64  Z13, 64(DI)
	VMOVDQU64  Z14, (DI)(BX*1)
	VMOVDQU64  Z15, 64(DI)(BX*1)
	LEAQ       (DI)(BX*2), DI
	ADDQ       $512, AX
	CMPQ       AX, R14
	JNE        rows
	TESTQ      R10, R10
	JNE        part
	VZEROUPPER
	RET

// TOKENS makes tokens in LOW and HIGH of the coefficients in Z3, whose places are so far
// from those before them as Z4 says, times 16. LONG tells which are too far. Z7 is how many
// bits a value has, and those are turned over if it is negative.
#define TOKENS(BASE, LONG, LOW, HIGH) \
	VPCMPGTW   Z18, Z4, LONG   \
	VPADDW     BASE, Z4, Z4    \
	VPSRAW     $15, Z3, Z5     \
	VPABSW     Z3, Z3          \
	VPSRLW     $6, Z3, Z6      \
	VPERMB.Z   Z19, Z3, K7, Z7 \
	VPERMB     Z20, Z6, Z6     \
	VPMAXUW    Z6, Z7, Z7      \
	VPSLLVW    Z7, Z21, Z6     \
	VPTERNLOGQ $0xb4, Z6, Z5, Z3 \
	VPADDW     Z7, Z4, Z4      \
	VMOVDQA64  Z22, LOW        \
	VMOVDQA64  Z23, HIGH       \
	VPERMI2W   Z3, Z4, LOW     \
	VPERMI2W   Z3, Z4, HIGH

// func tokensAVX512(out *uint32, block *[64]int16, n, components, at, other int, k *kindSymbols) (left, size int)
//
//	SI, CX  block and how many are left
//	DI      where its tokens go
//	R9, R11 its component, and the symbols for that
//	AX, BX  which coefficients of the two halves are not zero
TEXT ·tokensAVX512(SB), NOSPLIT, $0-72
	MOVQ         out+0(FP), DI
	MOVQ         block+8(FP), SI
	MOVQ         n+16(FP), CX
	MOVQ         components+24(FP), R8
	MOVQ         at+32(FP), R9
	MOVQ         other+40(FP), R10
	MOVQ         k+48(FP), DX
	MOVQ         R8, R12
	SHLQ         $7, R12
	NEGQ         R12                          // way to the block before
	XORL         R13, R13
	MOVL         $256, AX
	VPBROADCASTW AX, Z18
	VMOVDQU64    places<>(SB), Z16
	VMOVDQU64    before<>(SB), Z17
	VMOVDQU64    short<>(SB), Z19
	VMOVDQU64    long<>(SB), Z20
	VPTERNLOGD   $0xff, Z21, Z21, Z21
	VMOVDQU64    turns<>+0(SB), Z22
	VMOVDQU64    turns<>+64(SB), Z23
	VPXOR        X8, X8, X8
	MOVQ         $0x5555555555555555, AX
	KMOVQ        AX, K7
	PCALIGN      $64

block:
	TESTQ         R9, R9
	MOVQ          R10, R11
	CMOVQEQ       R13, R11
	ADDQ          DX, R11
	VMOVDQU64     (SI), Z0
	VMOVDQU64     64(SI), Z1
	VPINSRW       $0, (SI)(R12*1), X8, X2
	VPSUBW        Z2, Z0, Z0
	VPTESTMW      Z0, Z0, K1
	VPTESTMW      Z1, Z1, K2
	KMOVD         K1, AX
	KMOVD         K2, BX
	ORL           $1, AX
	KMOVD         AX, K1
	POPCNTL       AX, R15
	VPCOMPRESSW.Z Z0, K1, Z3
	VPCOMPRESSW.Z Z16, K1, Z4
	VPERMW        Z4, Z17, Z5
	VPSUBW        Z5, Z4, Z4
	TOKENS((R11), K3, Z10, Z11)
	VMOVDQU64     Z10, (DI)
	VMOVDQU64     Z11, 64(DI)
	LEAQ          (DI)(R15*4), R15
	TESTL         BX, BX
	JNE           upper

end:
	KORTESTD K3, K3
	JNE      done
	MOVL     128(R11), AX
	MOVL     AX, (R15)
	ADDQ     $4, R15

next:
	MOVQ    R15, DI
	ADDQ    $128, SI
	INCQ    R9
	CMPQ    R9, R8
	CMOVQEQ R13, R9
	DECQ    CX
	JNE     block

done:
	SUBQ out+0(FP), DI
	SHRQ $2, DI
	MOVQ CX, left+56(FP)
	MOVQ DI, size+64(FP)
	VZEROUPPER
	RET

upper:
	// The first place here is counted from the last one of the half before.
	TZCNTL        BX, R14
	LZCNTL        AX, AX
	LEAL          1(R14)(AX*1), AX
	SHLL          $4, AX
	VMOVD         AX, X9
	VPCOMPRESSW.Z Z1, K2, Z3
	VPCOMPRESSW.Z Z16, K2, Z4
	VPERMW        Z4, Z17, Z5
	VPSUBW        Z5, Z4, Z4
	VPADDW        Z9, Z4, Z4
	POPCNTL       BX, AX
	TOKENS(64(R11), K4, Z10, Z11)
	KORD          K4, K3, K3
	VMOVDQU64     Z10, (R15)
	VMOVDQU64     Z11, 64(R15)
	LEAQ          (R15)(AX*4), R15
	TESTL         BX, BX
	JPL           end
	KORTESTD      K3, K3
	JNE           done
	JMP           next
