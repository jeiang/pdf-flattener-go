//go:build !purego

#include "go_asm.h"
#include "textflag.h"

DATA zip<>+0(SB)/8, $0x0000001000000000
DATA zip<>+8(SB)/8, $0x0000001100000001
DATA zip<>+16(SB)/8, $0x0000001200000002
DATA zip<>+24(SB)/8, $0x0000001300000003
DATA zip<>+32(SB)/8, $0x0000001400000004
DATA zip<>+40(SB)/8, $0x0000001500000005
DATA zip<>+48(SB)/8, $0x0000001600000006
DATA zip<>+56(SB)/8, $0x0000001700000007
DATA zip<>+64(SB)/8, $0x0000001800000008
DATA zip<>+72(SB)/8, $0x0000001900000009
DATA zip<>+80(SB)/8, $0x0000001a0000000a
DATA zip<>+88(SB)/8, $0x0000001b0000000b
DATA zip<>+96(SB)/8, $0x0000001c0000000c
DATA zip<>+104(SB)/8, $0x0000001d0000000d
DATA zip<>+112(SB)/8, $0x0000001e0000000e
DATA zip<>+120(SB)/8, $0x0000001f0000000f
GLOBL zip<>(SB), RODATA|NOPTR, $128

DATA count16<>+0(SB)/8, $0x0000000100000000
DATA count16<>+8(SB)/8, $0x0000000300000002
DATA count16<>+16(SB)/8, $0x0000000500000004
DATA count16<>+24(SB)/8, $0x0000000700000006
DATA count16<>+32(SB)/8, $0x0000000900000008
DATA count16<>+40(SB)/8, $0x0000000b0000000a
DATA count16<>+48(SB)/8, $0x0000000d0000000c
DATA count16<>+56(SB)/8, $0x0000000f0000000e
GLOBL count16<>(SB), RODATA|NOPTR, $64

// PLACE sets Z6 to where the last pixels are, counted from the byte with the first, plus 16.
#define PLACE \
	VPANDD Z23, Z3, Z6 \
	VPSUBD Z6, Z4, Z6

// LIST lists the bytes of 16 spans, each of which is in one byte or in two. A sum is that
// of all values before a byte. Bytes that are the one before are not listed again.
#define LIST \
	VPSRLD       $3, Z3, Z7 \
	VPSRLD       $3, Z4, Z8 \
	VPADDD       Z10, Z7, Z7 \
	VPADDD       Z11, Z8, Z8 \
	VPSLLD       $8, Z6, Z6 \
	VPTERNLOGD   $0xf8, Z12, Z3, Z6 \
	VPSRAD       $31, Z2, Z2 \
	VPTERNLOGD   $0xf8, Z13, Z2, Z6 \
	VPERMB       Z14, Z6, Z6 \
	VPMOVDW      Z6, Y6 \
	VPSLLDQ      $1, Y6, Y0 \
	VPADDB       Y0, Y6, Y1 \
	VPSLLDQ      $2, Y1, Y0 \
	VPADDB       Y0, Y1, Y1 \
	VPSLLDQ      $4, Y1, Y0 \
	VPADDB       Y0, Y1, Y1 \
	VPSLLDQ      $8, Y1, Y0 \
	VPADDB       Y0, Y1, Y1 \
	VPERMB.Z     Y1, Y18, K7, Y0 \
	VPADDB       Y0, Y1, Y1 \
	VPADDB       Y21, Y1, Y1 \
	VPSUBB       Y6, Y1, Y6 \
	VPERMB       Y1, Y19, Y21 \
	VMOVDQA64    Z16, Z0 \
	VPERMI2D     Z8, Z7, Z0 \
	VMOVDQA64    Z17, Z1 \
	VPERMI2D     Z8, Z7, Z1 \
	VALIGND      $15, Z20, Z0, Z7 \
	VPCMPUD      $4, Z7, Z0, K1 \
	VALIGND      $15, Z0, Z1, Z8 \
	VPCMPUD      $4, Z8, Z1, K2 \
	VMOVDQA64    Z1, Z20 \
	KUNPCKWD     K1, K2, K3 \
	VPCOMPRESSB  Y6, K3, Y6 \
	VMOVDQU      Y6, list_val(DI)(R10*1) \
	VPCOMPRESSD  Z0, K1, Z0 \
	VMOVDQU32    Z0, list_pos(DI)(R10*4) \
	KMOVW        K1, BX \
	POPCNTL      BX, BX \
	ADDQ         BX, R10 \
	VPCOMPRESSD  Z1, K2, Z1 \
	VMOVDQU32    Z1, list_pos(DI)(R10*4) \
	KMOVW        K2, BX \
	POPCNTL      BX, BX \
	ADDQ         BX, R10

// func spansAVX512(l *list, pieces *[64]uint8, base, flip uint32, from, to, count int) (done, listed int)
//
//	AX, DX  number of the span and of the last plus 1
//	R10     bytes listed
//	Z20     position of the last byte, in the last place at least
//	Y21     sum of all values, in all bytes
TEXT ·spansAVX512(SB), NOSPLIT, $0-64
	MOVQ         l+0(FP), DI
	MOVQ         pieces+8(FP), SI
	MOVQ         from+24(FP), AX
	MOVQ         to+32(FP), DX
	MOVQ         count+40(FP), R10
	VPTERNLOGD   $0xff, Z24, Z24, Z24
	VPSRLD       $31, Z24, Z25                  // 1
	VPSRLD       $29, Z24, Z12                  // 7
	VPSRLD       $28, Z24, Z22                  // 15
	VPSLLD       $4, Z25, Z27                   // 16
	VPSLLD       $3, Z24, Z23                   // ^7
	VPSLLD       $5, Z24, Z26                   // ^31
	MOVL         base+16(FP), BX
	VPBROADCASTD BX, Z10
	VPADDD       Z24, Z10, Z11
	VPADDD       Z24, Z11, Z11                  // base - 2
	MOVL         flip+20(FP), BX
	VPBROADCASTD BX, Z9
	MOVL         $0x2020, BX
	VPBROADCASTD BX, Z13
	VMOVDQU64    (SI), Z14
	VMOVDQU64    zip<>+0(SB), Z16
	VMOVDQU64    zip<>+64(SB), Z17
	MOVL         $15, BX
	VPBROADCASTB BX, Y18
	MOVL         $31, BX
	VPBROADCASTB BX, Y19
	MOVL         $0xffff0000, BX
	KMOVD        BX, K7
	VPBROADCASTD (list_pos-4)(DI)(R10*4), Z20
	VPXORD       Z21, Z21, Z21
	NEGB         (list_val-1)(DI)(R10*1)

	// Behind the last come spans without pixels, in the byte that it ends in.
	MOVL         (list_above-4)(DI)(DX*4), BX
	MOVL         (list_here-4)(DI)(DX*4), CX
	CMPL         BX, CX
	CMOVLCS      CX, BX
	DECL         BX
	ANDL         $~7, BX
	INCL         BX
	VPBROADCASTD BX, Z0
	VMOVDQU32    Z0, list_above(DI)(DX*4)
	VMOVDQU32    Z0, list_here(DI)(DX*4)
	PCALIGN      $64

next:
	VMOVDQU32  list_above(DI)(AX*4), Z0
	VMOVDQU32  list_here(DI)(AX*4), Z1
	VPSLLD     $29, list_sides(DI)(AX*4), Z2
	VPMINUD    Z0, Z1, Z3                       // first pixel
	VPMAXUD    Z0, Z1, Z4
	VPADDD     Z22, Z4, Z4                      // last pixel, plus 16
	VPSUBD     Z1, Z0, Z5
	VPTERNLOGD $0x96, Z9, Z5, Z2                // below 0 if the pixels turn 0
	PLACE
	VPTESTMD   Z26, Z6, K1
	KORTESTW   K1, K1
	JNE        long                             // there are bytes in between
	LIST
	ADDQ       $16, AX

checked:
	CMPQ R10, $(const_partLimit-32)
	JGT  done
	CMPQ AX, DX
	JLT  next

done:
	CMPQ    AX, DX
	CMOVQGT DX, AX
	MOVQ    AX, done+48(FP)
	MOVQ    R10, listed+56(FP)
	VMOVDQU8 X21, X0
	VPEXTRB $0, X0, list_val(DI)(R10*1)
	MOVQ    count+40(FP), AX

	// Take the difference between one sum and the next.
value:
	VMOVDQU64 list_val(DI)(AX*1), Z0
	VPSUBB    (list_val-1)(DI)(AX*1), Z0, Z0
	VMOVDQU64 Z0, (list_val-1)(DI)(AX*1)
	ADDQ      $64, AX
	CMPQ      AX, R10
	JLE       value
	VZEROUPPER
	RET

long:
	// List the spans before the first such one, and its first byte.
	KMOVW        K1, CX
	TZCNTL       CX, CX
	VPANDD       Z23, Z3, Z0
	VPBROADCASTD CX, Z1
	VPERMD       Z0, Z1, Z0
	MOVL         $1, BX
	SHLXL        CX, BX, BX
	KMOVW        BX, K3
	NEGL         BX
	ADDL         BX, BX
	KMOVW        BX, K2
	VPORD        Z25, Z0, K2, Z3
	VPADDD       Z27, Z0, K2, Z4
	VPORD        Z12, Z0, K3, Z4
	VPADDD       Z27, Z4, K3, Z4
	PLACE
	LIST

	// The others follow, each of which but the last adds the same.
	ADDQ         CX, AX
	MOVL         list_above(DI)(AX*4), R8
	MOVL         list_here(DI)(AX*4), R9
	MOVL         list_sides(DI)(AX*4), R12
	SHLL         $29, R12
	XORL         flip+20(FP), R12
	MOVL         R8, R11
	SUBL         R9, R11
	XORL         R11, R12
	SARL         $31, R12
	ORL          $1, R12
	NEGL         R12                            // -1 if they turn 1, otherwise 1
	CMPL         R8, R9
	MOVL         R8, R11
	CMOVLHI      R9, R8                         // first pixel
	CMOVLHI      R11, R9
	DECL         R9                             // last pixel
	MOVL         $127, R13
	MOVL         R9, CX
	ANDL         $7, CX
	SHRXL        CX, R13, R13
	SHRL         $3, R8
	SHRL         $3, R9
	SUBL         R8, R9                         // bytes that follow
	ADDL         R9, R13
	IMULL        R12, R13                       // sum of their values
	ADDL         base+16(FP), R8
	INCL         R8
	VPBROADCASTD R8, Z0
	VPADDD       count16<>(SB), Z0, Z0
	VPBROADCASTB R12, X1
	VPMOVDB      Z0, X2
	VPBROADCASTB R8, X3
	VPSUBB       X3, X2, X2                     // 0 to 15
	VPXOR        X3, X3, X3
	VPSIGNB      X1, X2, X1
	VPADDB       X21, X1, X1
	SHLL         $4, R12
	VPBROADCASTB R12, X3
	LEAL         -1(R8)(R9*1), R8
	VPBROADCASTD R8, Z20
	VPBROADCASTB R13, Y2
	VPADDB       Y2, Y21, Y21
	LEAQ         (R10)(R9*1), R9

between:
	VMOVDQU32 Z0, list_pos(DI)(R10*4)
	VMOVDQU   X1, list_val(DI)(R10*1)
	VPADDD    Z27, Z0, Z0
	VPADDB    X3, X1, X1
	ADDQ      $16, R10
	CMPQ      R10, R9
	JLT       between
	MOVQ      R9, R10
	INCQ      AX
	JMP       checked
