//go:build !purego

#include "go_asm.h"
#include "textflag.h"

// parts takes from 32 tokens their lowest bytes, eight for the first half of each 16 bytes, and
// the bytes above those for the other half. The first of four tokens comes last.
DATA parts<>+0(SB)/8, $0x1014181c0004080c
DATA parts<>+8(SB)/8, $0x1115191d0105090d
DATA parts<>+16(SB)/8, $0x3034383c2024282c
DATA parts<>+24(SB)/8, $0x3135393d2125292d
DATA parts<>+32(SB)/8, $0x5054585c4044484c
DATA parts<>+40(SB)/8, $0x5155595d4145494d
DATA parts<>+48(SB)/8, $0x7074787c6064686c
DATA parts<>+56(SB)/8, $0x7175797d6165696d
GLOBL parts<>(SB), RODATA|NOPTR, $64

// values takes the upper halves of the same tokens.
DATA values<>+0(SB)/8, $0x0001000300050007
DATA values<>+8(SB)/8, $0x0009000b000d000f
DATA values<>+16(SB)/8, $0x0011001300150017
DATA values<>+24(SB)/8, $0x0019001b001d001f
DATA values<>+32(SB)/8, $0x0021002300250027
DATA values<>+40(SB)/8, $0x0029002b002d002f
DATA values<>+48(SB)/8, $0x0031003300350037
DATA values<>+56(SB)/8, $0x0039003b003d003f
GLOBL values<>(SB), RODATA|NOPTR, $64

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

DATA reversed<>+0(SB)/8, $0x0001020304050607
DATA reversed<>+8(SB)/8, $0x08090a0b0c0d0e0f
GLOBL reversed<>(SB), RODATA|NOPTR, $16

// halves is the matrix that has the halves of a byte trade places.
DATA halves<>+0(SB)/8, $0x1020408001020408
GLOBL halves<>(SB), RODATA|NOPTR, $8

DATA longest<>+0(SB)/8, $57
GLOBL longest<>(SB), RODATA|NOPTR, $8

DATA top<>+0(SB)/4, $0x80808080
GLOBL top<>(SB), RODATA|NOPTR, $4

DATA symbol<>+0(SB)/4, $(1<<const_tokenBits-1)
GLOBL symbol<>(SB), RODATA|NOPTR, $4

DATA code<>+0(SB)/4, $(1<<27-1)
GLOBL code<>(SB), RODATA|NOPTR, $4

// LOOKUP sets OUT to what a table for each kind has at the places in Z2.
#define LOOKUP(A, B, C, D, OUT) \
	VMOVDQA64 Z2, OUT       \
	VPERMI2B  B, A, K4, OUT \
	VPERMI2B  D, C, K2, OUT

// JOIN makes one code of every four in W. N has their sizes, and then that of the four; P gets
// the sums of those before.
#define JOIN(W, N, P) \
	VPSUBW.Z N, Z11, K7, Z2 \
	VPSLLVW  Z2, W, W       \
	VPSRLVD  Z2, W, W       \
	VPMADDWD Z10, N, Z3     \
	VPSUBD.Z Z3, Z9, K7, Z2 \
	VPSLLVD  Z2, W, W       \
	VPSRLVQ  Z2, W, W       \
	VPSADBW  Z31, N, N      \
	VPERMB   N, Z28, P      \
	VPSADBW  Z31, P, P

// PLACE moves the 8 codes in C, whose sizes are in N and the sums of those before each in P, to
// their places behind the start of a byte. N gets the size of what fills bytes then, and Z2 what
// is behind that.
#define PLACE(C, N, P) \
	VPADDQ  Z14, P, P   \
	VPANDQ  Z15, P, P   \
	VPADDQ  N, P, N     \
	VPRORVQ N, C, C     \
	VPERMQ  N, Z15, Z14 \
	VPANDNQ N, Z15, N   \
	VPSLLVQ N, C, Z2

// CARRY has Z2 take into account one more code before each.
#define CARRY(C, N) \
	VALIGNQ $7, Z8, Z2, Z2 \
	VPORQ   C, Z2, Z2      \
	VPSLLVQ N, Z2, Z2

// STORE fills the first byte of each code up with the end of the one before, and writes all
// but the bytes behind the last full one.
#define STORE(C, N) \
	VALIGNQ     $7, Z8, Z2, Z3 \
	VMOVDQA64   Z2, Z8         \
	VPORQ       Z3, C, C       \
	VPSHUFB     Z13, C, C      \
	VPSLLVQ     N, Z12, N      \
	VPTESTNMB   N, N, K5       \
	VPCOMPRESSB C, K5, C       \
	VMOVDQU64   C, (DI)        \
	KMOVQ       K5, AX         \
	POPCNTQ     AX, AX         \
	ADDQ        AX, DI

// func writeAVX512(p *packer, e *Encoder, tokens *uint32, blocks int) (size int)
//
//	SI, CX  tokens and how many blocks of 64 are left
//	DI      where the next byte goes
//	Z8, Z14 the bits that do not fill a byte, on top of the last place, and in the lowest three
//	        bits how many
//	Z16-Z27 codes
TEXT ·writeAVX512(SB), NOSPLIT, $0-40
	MOVQ            p+0(FP), DX
	MOVQ            e+8(FP), BX
	MOVQ            tokens+16(FP), SI
	MOVQ            blocks+24(FP), CX
	LEAQ            packer_buf(DX), DI
	LEAQ            Encoder_codes(BX), R10
	ADDQ            $Encoder_split, BX
	MOVL            packer_n(DX), R9
	VPBROADCASTQ    R9, Z14
	BZHIQ           R9, packer_acc(DX), R8
	NEGL            R9
	SHLXQ           R9, R8, R8
	VPBROADCASTQ    R8, Z8
	VMOVDQU64       splitCodes_low+0(BX), Z16
	VMOVDQU64       splitCodes_low+64(BX), Z17
	VMOVDQU64       splitCodes_low+128(BX), Z18
	VMOVDQU64       splitCodes_low+192(BX), Z19
	VMOVDQU64       splitCodes_high+0(BX), Z20
	VMOVDQU64       splitCodes_high+64(BX), Z21
	VMOVDQU64       splitCodes_high+128(BX), Z22
	VMOVDQU64       splitCodes_high+192(BX), Z23
	VMOVDQU64       splitCodes_size+0(BX), Z24
	VMOVDQU64       splitCodes_size+64(BX), Z25
	VMOVDQU64       splitCodes_size+128(BX), Z26
	VMOVDQU64       splitCodes_size+192(BX), Z27
	VMOVDQU64       before<>(SB), Z28
	VMOVDQU64       parts<>(SB), Z29
	VMOVDQU64       values<>(SB), Z30
	VPXORD          Z31, Z31, Z31
	VBROADCASTI32X4 reversed<>(SB), Z13
	VPTERNLOGD      $0xff, Z12, Z12, Z12
	VPSRLQ          $61, Z12, Z15
	VPSRLW          $15, Z12, Z10
	VPSLLW          $4, Z10, Z11
	VPSRLD          $31, Z12, Z9
	VPSLLD          $5, Z9, Z9
	MOVL            $0x55555555, AX
	KMOVD           AX, K7
	PCALIGN         $64

block:
	// Z0 has the symbols and Z1 what is above them. Z2 has their places in the tables: the
	// symbol with its halves changed, or the number after it for a first coefficient.
	VMOVDQU64           (SI), Z0
	VMOVDQU64           64(SI), Z1
	VMOVDQU64           128(SI), Z2
	VMOVDQU64           192(SI), Z3
	VMOVDQA64           Z29, Z4
	VMOVDQA64           Z29, Z5
	VPERMI2B            Z1, Z0, Z4
	VPERMI2B            Z3, Z2, Z5
	VMOVDQA64           Z30, Z6
	VMOVDQA64           Z30, Z7
	VPERMI2W            Z1, Z0, Z6
	VPERMI2W            Z3, Z2, Z7
	VPUNPCKLQDQ         Z5, Z4, Z0
	VPUNPCKHQDQ         Z5, Z4, Z1
	VPSLLW              $7, Z1, Z2
	VPSLLW              $6, Z1, Z3
	VPMOVB2M            Z2, K1
	VPMOVB2M            Z3, K2
	KNOTQ               K2, K4
	VPSUBB              Z12, Z0, Z2
	VGF2P8AFFINEQB.BCST $0, halves<>(SB), Z0, K1, Z2
	LOOKUP(Z16, Z17, Z18, Z19, Z3)
	LOOKUP(Z20, Z21, Z22, Z23, Z4)
	LOOKUP(Z24, Z25, Z26, Z27, Z5)

	// The size of what has no place there gets too large, too.
	VPTERNLOGD.BCST $0xf8, top<>(SB), Z2, Z5
	VPUNPCKLBW   Z4, Z3, Z0
	VPUNPCKHBW   Z4, Z3, Z1
	VPORQ        Z6, Z0, Z0
	VPORQ        Z7, Z1, Z1
	VPUNPCKLBW   Z31, Z5, Z4
	VPUNPCKHBW   Z31, Z5, Z5
	JOIN(Z0, Z4, Z6)
	JOIN(Z1, Z5, Z7)
	VPCMPUQ.BCST $6, longest<>(SB), Z4, K5
	VPCMPUQ.BCST $6, longest<>(SB), Z5, K6
	KORTESTB     K5, K6
	JNE          long

	// Four tokens take 4 bits at least, so a byte has bits of no more than two before.
	PLACE(Z0, Z4, Z6)
	CARRY(Z0, Z4)
	STORE(Z0, Z4)
	PLACE(Z1, Z5, Z7)
	CARRY(Z1, Z5)
	STORE(Z1, Z5)
	ADDQ         $256, SI

next:
	DECQ CX
	JNE  block

	VMOVQ         X14, R9
	ANDL          $7, R9
	MOVL          R9, packer_n(DX)
	NEGL          R9
	VEXTRACTI64X2 $3, Z8, X0
	VPEXTRQ       $1, X0, R8
	SHRXQ         R9, R8, R8
	MOVQ          R8, packer_acc(DX)
	LEAQ          packer_buf(DX), AX
	SUBQ          AX, DI
	MOVQ          DI, size+32(FP)
	VZEROUPPER
	RET

	// A token is not in the tables or has more than 16 bits, or four have more than 57. So look
	// all up in the codebook itself, and join only pairs.
long:
	MOVL $4, R11

some:
	VPSHUFD         $0xb1, (SI), Z0
	VPANDD.BCST     symbol<>(SB), Z0, Z1
	KXNORW          K1, K1, K1
	VPGATHERDD      (R10)(Z1*4), K1, Z5
	VPSRLD          $16, Z0, Z0
	VPTERNLOGD.BCST $0xf8, code<>(SB), Z5, Z0
	VPSRLD          $27, Z5, Z4
	VPSUBD.Z        Z4, Z9, K7, Z2
	VPSLLVD         Z2, Z0, Z0
	VPSRLVQ         Z2, Z0, Z0
	VPSADBW         Z31, Z4, Z4
	VPERMB          Z4, Z28, Z6
	VPSADBW         Z31, Z6, Z6

	// Two tokens take 2 bits at least.
	PLACE(Z0, Z4, Z6)
	CARRY(Z0, Z4)
	CARRY(Z0, Z4)
	CARRY(Z0, Z4)
	STORE(Z0, Z4)
	ADDQ $64, SI
	DECL R11
	JNE  some
	JMP  next
