//go:build !purego

#include "textflag.h"

DATA weights<>+0(SB)/1, $32
DATA weights<>+1(SB)/1, $31
DATA weights<>+2(SB)/1, $30
DATA weights<>+3(SB)/1, $29
DATA weights<>+4(SB)/1, $28
DATA weights<>+5(SB)/1, $27
DATA weights<>+6(SB)/1, $26
DATA weights<>+7(SB)/1, $25
DATA weights<>+8(SB)/1, $24
DATA weights<>+9(SB)/1, $23
DATA weights<>+10(SB)/1, $22
DATA weights<>+11(SB)/1, $21
DATA weights<>+12(SB)/1, $20
DATA weights<>+13(SB)/1, $19
DATA weights<>+14(SB)/1, $18
DATA weights<>+15(SB)/1, $17
DATA weights<>+16(SB)/1, $16
DATA weights<>+17(SB)/1, $15
DATA weights<>+18(SB)/1, $14
DATA weights<>+19(SB)/1, $13
DATA weights<>+20(SB)/1, $12
DATA weights<>+21(SB)/1, $11
DATA weights<>+22(SB)/1, $10
DATA weights<>+23(SB)/1, $9
DATA weights<>+24(SB)/1, $8
DATA weights<>+25(SB)/1, $7
DATA weights<>+26(SB)/1, $6
DATA weights<>+27(SB)/1, $5
DATA weights<>+28(SB)/1, $4
DATA weights<>+29(SB)/1, $3
DATA weights<>+30(SB)/1, $2
DATA weights<>+31(SB)/1, $1
GLOBL weights<>(SB), RODATA|NOPTR, $32

// func adlerAVX2(p *byte, n int) (a, b uint32)
//
// For 32 bytes b grows by 32 times what a was before them, and by each byte as
// often as its weight says.
TEXT ·adlerAVX2(SB), NOSPLIT, $0-24
	MOVQ     p+0(FP), SI
	MOVQ     n+8(FP), CX
	MOVL     $1, R8
	XORL     R9, R9
	MOVL     $65521, R10
	VMOVDQU  weights<>(SB), Y12
	VPCMPEQW Y13, Y13, Y13
	VPSRLW   $15, Y13, Y13
	VPXOR    Y14, Y14, Y14

block:
	// The sums of so many bytes fit in 32 bits.
	MOVQ    $5536, BX
	CMPQ    CX, BX
	CMOVQLT CX, BX
	SUBQ    BX, CX
	MOVQ    R8, AX
	IMULQ   BX, AX
	ADDQ    AX, R9
	VPXOR   Y0, Y0, Y0
	VPXOR   Y1, Y1, Y1
	VPXOR   Y2, Y2, Y2

loop:
	VMOVDQU    (SI), Y3
	VPADDD     Y0, Y1, Y1
	VPSADBW    Y14, Y3, Y4
	VPMADDUBSW Y12, Y3, Y5
	VPADDD     Y4, Y0, Y0
	VPMADDWD   Y13, Y5, Y5
	VPADDD     Y5, Y2, Y2
	ADDQ       $32, SI
	SUBQ       $32, BX
	JNZ        loop

	VPSLLD       $5, Y1, Y1
	VPADDD       Y1, Y2, Y2
	VEXTRACTI128 $1, Y0, X3
	VEXTRACTI128 $1, Y2, X5
	VPADDD       X3, X0, X0
	VPADDD       X5, X2, X2
	VPSHUFD      $0x4e, X0, X3
	VPSHUFD      $0x4e, X2, X5
	VPADDD       X3, X0, X0
	VPADDD       X5, X2, X2
	VPSHUFD      $0xb1, X2, X5
	VPADDD       X5, X2, X2
	VMOVD        X0, AX
	ADDL         R8, AX
	XORL         DX, DX
	DIVL         R10
	MOVL         DX, R8
	VMOVD        X2, AX
	ADDQ         R9, AX
	XORL         DX, DX
	DIVL         R10
	MOVL         DX, R9
	TESTQ        CX, CX
	JNZ          block
	MOVL         R8, a+16(FP)
	MOVL         R9, b+20(FP)
	VZEROUPPER
	RET
