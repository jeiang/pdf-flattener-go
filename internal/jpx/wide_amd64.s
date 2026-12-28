//go:build !purego

#include "textflag.h"

// All loops count AX up to n, a multiple of eight that is not zero.

// func lift53EvenAVX2(dst, a, b *int32, n int)
TEXT ·lift53EvenAVX2(SB), NOSPLIT, $0-32
	MOVQ     dst+0(FP), DI
	MOVQ     a+8(FP), SI
	MOVQ     b+16(FP), DX
	MOVQ     n+24(FP), CX
	VPCMPEQD Y15, Y15, Y15
	VPSRLD   $31, Y15, Y15
	VPSLLD   $1, Y15, Y15
	XORQ     AX, AX

loop:
	VMOVDQU (SI)(AX*4), Y0
	VPADDD  (DX)(AX*4), Y0, Y0
	VPADDD  Y15, Y0, Y0
	VPSRAD  $2, Y0, Y0
	VMOVDQU (DI)(AX*4), Y1
	VPSUBD  Y0, Y1, Y1
	VMOVDQU Y1, (DI)(AX*4)
	ADDQ    $8, AX
	CMPQ    AX, CX
	JLT     loop
	VZEROUPPER
	RET

// func lift53OddAVX2(dst, a, b *int32, n int)
TEXT ·lift53OddAVX2(SB), NOSPLIT, $0-32
	MOVQ dst+0(FP), DI
	MOVQ a+8(FP), SI
	MOVQ b+16(FP), DX
	MOVQ n+24(FP), CX
	XORQ AX, AX

loop:
	VMOVDQU (SI)(AX*4), Y0
	VPADDD  (DX)(AX*4), Y0, Y0
	VPSRAD  $1, Y0, Y0
	VPADDD  (DI)(AX*4), Y0, Y0
	VMOVDQU Y0, (DI)(AX*4)
	ADDQ    $8, AX
	CMPQ    AX, CX
	JLT     loop
	VZEROUPPER
	RET

// func lift53AVX2(a, b, c, d *int32, n int)
TEXT ·lift53AVX2(SB), NOSPLIT, $0-40
	MOVQ     a+0(FP), SI
	MOVQ     b+8(FP), DI
	MOVQ     c+16(FP), R8
	MOVQ     d+24(FP), R9
	MOVQ     n+32(FP), CX
	VPCMPEQD Y15, Y15, Y15
	VPSRLD   $31, Y15, Y15
	VPSLLD   $1, Y15, Y15
	XORQ     AX, AX

loop:
	VMOVDQU (DI)(AX*4), Y1
	VPADDD  (R9)(AX*4), Y1, Y0
	VPADDD  Y15, Y0, Y0
	VPSRAD  $2, Y0, Y0
	VMOVDQU (R8)(AX*4), Y2
	VPSUBD  Y0, Y2, Y2
	VMOVDQU Y2, (R8)(AX*4)
	VPADDD  (SI)(AX*4), Y2, Y2
	VPSRAD  $1, Y2, Y2
	VPADDD  Y2, Y1, Y1
	VMOVDQU Y1, (DI)(AX*4)
	ADDQ    $8, AX
	CMPQ    AX, CX
	JLT     loop
	VZEROUPPER
	RET

// func lift97StepAVX2(dst, a, b *float32, n int, f float32)
TEXT ·lift97StepAVX2(SB), NOSPLIT, $0-36
	MOVQ         dst+0(FP), DI
	MOVQ         a+8(FP), SI
	MOVQ         b+16(FP), DX
	MOVQ         n+24(FP), CX
	VBROADCASTSS f+32(FP), Y15
	XORQ         AX, AX

loop:
	VMOVUPS (SI)(AX*4), Y0
	VADDPS  (DX)(AX*4), Y0, Y0
	VMULPS  Y15, Y0, Y0
	VADDPS  (DI)(AX*4), Y0, Y0
	VMOVUPS Y0, (DI)(AX*4)
	ADDQ    $8, AX
	CMPQ    AX, CX
	JLT     loop
	VZEROUPPER
	RET

// func lift97AVX2(rows *[6]*float32, n int, f *[4]float32)
TEXT ·lift97AVX2(SB), NOSPLIT, $0-24
	MOVQ         rows+0(FP), BX
	MOVQ         n+8(FP), CX
	MOVQ         f+16(FP), DX
	VBROADCASTSS 0(DX), Y12
	VBROADCASTSS 4(DX), Y13
	VBROADCASTSS 8(DX), Y14
	VBROADCASTSS 12(DX), Y15
	MOVQ         0(BX), R8
	MOVQ         8(BX), R9
	MOVQ         16(BX), R10
	MOVQ         24(BX), R11
	MOVQ         32(BX), R12
	MOVQ         40(BX), R13
	XORQ         AX, AX

loop:
	VMOVUPS (R11)(AX*4), Y3
	VADDPS  (R13)(AX*4), Y3, Y0
	VMULPS  Y12, Y0, Y0
	VADDPS  (R12)(AX*4), Y0, Y4
	VMOVUPS (R10)(AX*4), Y2
	VADDPS  Y4, Y2, Y0
	VMULPS  Y13, Y0, Y0
	VADDPS  Y3, Y0, Y3
	VMOVUPS (R9)(AX*4), Y1
	VADDPS  Y3, Y1, Y0
	VMULPS  Y14, Y0, Y0
	VADDPS  Y2, Y0, Y2
	VADDPS  (R8)(AX*4), Y2, Y0
	VMULPS  Y15, Y0, Y0
	VADDPS  Y1, Y0, Y1
	VMOVUPS Y1, (R9)(AX*4)
	VMOVUPS Y2, (R10)(AX*4)
	VMOVUPS Y3, (R11)(AX*4)
	VMOVUPS Y4, (R12)(AX*4)
	ADDQ    $8, AX
	CMPQ    AX, CX
	JLT     loop
	VZEROUPPER
	RET

// func interleaveAVX2(dst, a, b *int32, n int)
TEXT ·interleaveAVX2(SB), NOSPLIT, $0-32
	MOVQ dst+0(FP), DI
	MOVQ a+8(FP), SI
	MOVQ b+16(FP), DX
	MOVQ n+24(FP), CX
	XORQ AX, AX

loop:
	VMOVDQU    (SI)(AX*4), Y0
	VMOVDQU    (DX)(AX*4), Y1
	VPUNPCKLDQ Y1, Y0, Y2
	VPUNPCKHDQ Y1, Y0, Y3
	VPERM2I128 $0x20, Y3, Y2, Y4
	VPERM2I128 $0x31, Y3, Y2, Y5
	VMOVDQU    Y4, (DI)(AX*8)
	VMOVDQU    Y5, 32(DI)(AX*8)
	ADDQ       $8, AX
	CMPQ       AX, CX
	JLT        loop
	VZEROUPPER
	RET

// func scaleIntsAVX2(p *int32, n int, scale float32)
TEXT ·scaleIntsAVX2(SB), NOSPLIT, $0-20
	MOVQ         p+0(FP), DI
	MOVQ         n+8(FP), CX
	VBROADCASTSS scale+16(FP), Y15
	XORQ         AX, AX

loop:
	VCVTDQ2PS (DI)(AX*4), Y0
	VMULPS    Y15, Y0, Y0
	VMOVUPS   Y0, (DI)(AX*4)
	ADDQ      $8, AX
	CMPQ      AX, CX
	JLT       loop
	VZEROUPPER
	RET

// func scaleFloatsAVX2(p *float32, n int, scale float32)
TEXT ·scaleFloatsAVX2(SB), NOSPLIT, $0-20
	MOVQ         p+0(FP), DI
	MOVQ         n+8(FP), CX
	VBROADCASTSS scale+16(FP), Y15
	XORQ         AX, AX

loop:
	VMULPS  (DI)(AX*4), Y15, Y0
	VMOVUPS Y0, (DI)(AX*4)
	ADDQ    $8, AX
	CMPQ    AX, CX
	JLT     loop
	VZEROUPPER
	RET

// func mixFloatsAVX2(red, green, blue *float32, n int, f *[5]float32)
TEXT ·mixFloatsAVX2(SB), NOSPLIT, $0-40
	MOVQ         red+0(FP), DI
	MOVQ         green+8(FP), SI
	MOVQ         blue+16(FP), DX
	MOVQ         n+24(FP), CX
	MOVQ         f+32(FP), BX
	VBROADCASTSS 0(BX), Y11
	VBROADCASTSS 4(BX), Y12
	VBROADCASTSS 8(BX), Y13
	VBROADCASTSS 12(BX), Y14
	VBROADCASTSS 16(BX), Y15
	XORQ         AX, AX

loop:
	VMOVUPS (DI)(AX*4), Y0
	VMOVUPS (DX)(AX*4), Y2
	VMULPS  Y11, Y0, Y3
	VMULPS  (SI)(AX*4), Y12, Y4
	VMULPS  Y13, Y2, Y5
	VADDPS  Y4, Y3, Y3
	VADDPS  Y5, Y3, Y3
	VSUBPS  Y3, Y2, Y2
	VMULPS  Y14, Y2, Y2
	VSUBPS  Y3, Y0, Y0
	VMULPS  Y15, Y0, Y0
	VMOVUPS Y3, (DI)(AX*4)
	VMOVUPS Y2, (SI)(AX*4)
	VMOVUPS Y0, (DX)(AX*4)
	ADDQ    $8, AX
	CMPQ    AX, CX
	JLT     loop
	VZEROUPPER
	RET

// func unmixIntsAVX2(y, u, v *int32, n int)
TEXT ·unmixIntsAVX2(SB), NOSPLIT, $0-32
	MOVQ y+0(FP), DI
	MOVQ u+8(FP), SI
	MOVQ v+16(FP), DX
	MOVQ n+24(FP), CX
	XORQ AX, AX

loop:
	VMOVDQU (SI)(AX*4), Y1
	VMOVDQU (DX)(AX*4), Y2
	VPADDD  Y2, Y1, Y3
	VPSRAD  $2, Y3, Y3
	VMOVDQU (DI)(AX*4), Y0
	VPSUBD  Y3, Y0, Y0
	VPADDD  Y0, Y2, Y2
	VPADDD  Y0, Y1, Y1
	VMOVDQU Y2, (DI)(AX*4)
	VMOVDQU Y0, (SI)(AX*4)
	VMOVDQU Y1, (DX)(AX*4)
	ADDQ    $8, AX
	CMPQ    AX, CX
	JLT     loop
	VZEROUPPER
	RET

// func unmixFloatsAVX2(y, cb, cr *float32, n int, f *[4]float32)
TEXT ·unmixFloatsAVX2(SB), NOSPLIT, $0-40
	MOVQ         y+0(FP), DI
	MOVQ         cb+8(FP), SI
	MOVQ         cr+16(FP), DX
	MOVQ         n+24(FP), CX
	MOVQ         f+32(FP), BX
	VBROADCASTSS 0(BX), Y12
	VBROADCASTSS 4(BX), Y13
	VBROADCASTSS 8(BX), Y14
	VBROADCASTSS 12(BX), Y15
	XORQ         AX, AX

loop:
	VMOVUPS (DI)(AX*4), Y0
	VMOVUPS (SI)(AX*4), Y1
	VMOVUPS (DX)(AX*4), Y2
	VMULPS  Y12, Y2, Y3
	VADDPS  Y3, Y0, Y3
	VMULPS  Y13, Y1, Y4
	VSUBPS  Y4, Y0, Y4
	VMULPS  Y14, Y2, Y5
	VSUBPS  Y5, Y4, Y4
	VMULPS  Y15, Y1, Y5
	VADDPS  Y5, Y0, Y5
	VMOVUPS Y3, (DI)(AX*4)
	VMOVUPS Y4, (SI)(AX*4)
	VMOVUPS Y5, (DX)(AX*4)
	ADDQ    $8, AX
	CMPQ    AX, CX
	JLT     loop
	VZEROUPPER
	RET

// func clipIntsAVX2(p *int32, n int, half, top int32)
TEXT ·clipIntsAVX2(SB), NOSPLIT, $0-24
	MOVQ         p+0(FP), DI
	MOVQ         n+8(FP), CX
	MOVL         half+16(FP), AX
	VMOVD        AX, X14
	MOVL         top+20(FP), AX
	VMOVD        AX, X15
	VPBROADCASTD X14, Y14
	VPBROADCASTD X15, Y15
	VPXOR        Y13, Y13, Y13
	XORQ         AX, AX

loop:
	VPADDD  (DI)(AX*4), Y14, Y0
	VPMAXSD Y13, Y0, Y0
	VPMINSD Y15, Y0, Y0
	VMOVDQU Y0, (DI)(AX*4)
	ADDQ    $8, AX
	CMPQ    AX, CX
	JLT     loop
	VZEROUPPER
	RET

// func clipFloatsAVX2(p *float32, n int, half, top float32)
TEXT ·clipFloatsAVX2(SB), NOSPLIT, $0-24
	MOVQ         p+0(FP), DI
	MOVQ         n+8(FP), CX
	VBROADCASTSS half+16(FP), Y14
	VBROADCASTSS top+20(FP), Y15
	VXORPS       Y13, Y13, Y13
	XORQ         AX, AX

loop:
	VADDPS    (DI)(AX*4), Y14, Y0
	VMAXPS    Y13, Y0, Y0
	VMINPS    Y15, Y0, Y0
	VCVTPS2DQ Y0, Y0
	VMOVDQU   Y0, (DI)(AX*4)
	ADDQ      $8, AX
	CMPQ      AX, CX
	JLT       loop
	VZEROUPPER
	RET
