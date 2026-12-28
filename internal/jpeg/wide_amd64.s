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
