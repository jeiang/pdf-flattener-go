//go:build !purego

#include "go_asm.h"
#include "textflag.h"

// All loops count AX up to n, which is not zero. It is a multiple of eight, except for
// both versions of lift97, which finish the last vector in the memory behind the rows.

// GATHER puts a row of all cells next to one another. It writes whole vectors V of COUNT
// values, also behind a cell, where the next one goes.
#define GATHER(V, COUNT, PREPARE, MAKE) \
	MOVQ      dst+0(FP), DI       \
	MOVQ      words+8(FP), SI     \
	MOVQ      cells+16(FP), BX    \
	MOVQ      n+24(FP), CX        \
	MOVQ      y+32(FP), DX        \
next:                             \
	MOVLQSX   cell_pitch(BX), R8  \
	IMULQ     DX, R8              \
	MOVLQSX   cell_at(BX), AX     \
	ADDQ      AX, R8              \
	LEAQ      (SI)(R8*2), R8      \
	MOVLQSX   cell_width(BX), R9  \
	LEAQ      (DI)(R9*4), R10     \
	PREPARE(V)                    \
more:                             \
	VPMOVSXWD (R8), V             \
	MAKE(V)                       \
	VMOVUPS   V, (DI)             \
	ADDQ      $(2*COUNT), R8      \
	ADDQ      $(4*COUNT), DI      \
	SUBQ      $COUNT, R9          \
	JGT       more                \
	MOVQ      R10, DI             \
	ADDQ      $cell__size, BX     \
	DECQ      CX                  \
	JNE       next                \
	VZEROUPPER                    \
	RET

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

// func lift97AVX2(r0, r1, r2, r3, r4, r5 *float32, n int, f *[4]float32)
TEXT ·lift97AVX2(SB), NOSPLIT, $0-64
	MOVQ         r0+0(FP), R8
	MOVQ         r1+8(FP), R9
	MOVQ         r2+16(FP), R10
	MOVQ         r3+24(FP), R11
	MOVQ         r4+32(FP), R12
	MOVQ         r5+40(FP), R13
	MOVQ         n+48(FP), CX
	MOVQ         f+56(FP), DX
	VBROADCASTSS 0(DX), Y12
	VBROADCASTSS 4(DX), Y13
	VBROADCASTSS 8(DX), Y14
	VBROADCASTSS 12(DX), Y15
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

// func lift97TwiceAVX2(r0, r1, r2, r3, r4, r5, r6, r7 *float32, n int, f *[4]float32)
TEXT ·lift97TwiceAVX2(SB), NOSPLIT, $0-80
	MOVQ         r0+0(FP), R8
	MOVQ         r1+8(FP), R9
	MOVQ         r2+16(FP), R10
	MOVQ         r3+24(FP), R11
	MOVQ         r4+32(FP), R12
	MOVQ         r5+40(FP), R13
	MOVQ         r6+48(FP), DI
	MOVQ         r7+56(FP), SI
	MOVQ         n+64(FP), CX
	MOVQ         f+72(FP), DX
	VBROADCASTSS 0(DX), Y12
	VBROADCASTSS 4(DX), Y13
	VBROADCASTSS 8(DX), Y14
	VBROADCASTSS 12(DX), Y15
	XORQ         AX, AX

loop:
	VMOVUPS (R11)(AX*4), Y3
	VMOVUPS (R13)(AX*4), Y5
	VADDPS  Y5, Y3, Y0
	VADDPS  (SI)(AX*4), Y5, Y1
	VMULPS  Y12, Y0, Y0
	VMULPS  Y12, Y1, Y1
	VADDPS  (R12)(AX*4), Y0, Y4
	VADDPS  (DI)(AX*4), Y1, Y6
	VMOVUPS (R10)(AX*4), Y2
	VADDPS  Y4, Y2, Y0
	VADDPS  Y6, Y4, Y1
	VMULPS  Y13, Y0, Y0
	VMULPS  Y13, Y1, Y1
	VADDPS  Y3, Y0, Y3
	VADDPS  Y5, Y1, Y5
	VMOVUPS (R9)(AX*4), Y7
	VADDPS  Y3, Y7, Y0
	VADDPS  Y5, Y3, Y1
	VMULPS  Y14, Y0, Y0
	VMULPS  Y14, Y1, Y1
	VADDPS  Y2, Y0, Y2
	VADDPS  Y4, Y1, Y4
	VADDPS  (R8)(AX*4), Y2, Y0
	VADDPS  Y4, Y2, Y1
	VMULPS  Y15, Y0, Y0
	VMULPS  Y15, Y1, Y1
	VADDPS  Y7, Y0, Y7
	VADDPS  Y3, Y1, Y3
	VMOVUPS Y7, (R9)(AX*4)
	VMOVUPS Y2, (R10)(AX*4)
	VMOVUPS Y3, (R11)(AX*4)
	VMOVUPS Y4, (R12)(AX*4)
	VMOVUPS Y5, (R13)(AX*4)
	VMOVUPS Y6, (DI)(AX*4)
	ADDQ    $8, AX
	CMPQ    AX, CX
	JLT     loop
	VZEROUPPER
	RET

// func lift97TwiceAVX512(r0, r1, r2, r3, r4, r5, r6, r7 *float32, n int, f *[4]float32)
TEXT ·lift97TwiceAVX512(SB), NOSPLIT, $0-80
	MOVQ         r0+0(FP), R8
	MOVQ         r1+8(FP), R9
	MOVQ         r2+16(FP), R10
	MOVQ         r3+24(FP), R11
	MOVQ         r4+32(FP), R12
	MOVQ         r5+40(FP), R13
	MOVQ         r6+48(FP), DI
	MOVQ         r7+56(FP), SI
	MOVQ         n+64(FP), CX
	MOVQ         f+72(FP), DX
	VBROADCASTSS 0(DX), Z12
	VBROADCASTSS 4(DX), Z13
	VBROADCASTSS 8(DX), Z14
	VBROADCASTSS 12(DX), Z15
	XORQ         AX, AX

loop:
	VMOVUPS (R11)(AX*4), Z3
	VMOVUPS (R13)(AX*4), Z5
	VADDPS  Z5, Z3, Z0
	VADDPS  (SI)(AX*4), Z5, Z1
	VMULPS  Z12, Z0, Z0
	VMULPS  Z12, Z1, Z1
	VADDPS  (R12)(AX*4), Z0, Z4
	VADDPS  (DI)(AX*4), Z1, Z6
	VMOVUPS (R10)(AX*4), Z2
	VADDPS  Z4, Z2, Z0
	VADDPS  Z6, Z4, Z1
	VMULPS  Z13, Z0, Z0
	VMULPS  Z13, Z1, Z1
	VADDPS  Z3, Z0, Z3
	VADDPS  Z5, Z1, Z5
	VMOVUPS (R9)(AX*4), Z7
	VADDPS  Z3, Z7, Z0
	VADDPS  Z5, Z3, Z1
	VMULPS  Z14, Z0, Z0
	VMULPS  Z14, Z1, Z1
	VADDPS  Z2, Z0, Z2
	VADDPS  Z4, Z1, Z4
	VADDPS  (R8)(AX*4), Z2, Z0
	VADDPS  Z4, Z2, Z1
	VMULPS  Z15, Z0, Z0
	VMULPS  Z15, Z1, Z1
	VADDPS  Z7, Z0, Z7
	VADDPS  Z3, Z1, Z3
	VMOVUPS Z7, (R9)(AX*4)
	VMOVUPS Z2, (R10)(AX*4)
	VMOVUPS Z3, (R11)(AX*4)
	VMOVUPS Z4, (R12)(AX*4)
	VMOVUPS Z5, (R13)(AX*4)
	VMOVUPS Z6, (DI)(AX*4)
	ADDQ    $16, AX
	CMPQ    AX, CX
	JLT     loop
	VZEROUPPER
	RET

// The horizontal transforms take eight pairs of samples at a time. DX points to the
// high-pass ones, SI to the low-pass ones, which are one element further along if the row
// begins with a high-pass one. In vectors, "from i-1" means the pairs i-1 to i+6.

// turn moves all elements one up, and the last one to the front.
DATA turn<>+0(SB)/8, $0x0605040302010007
GLOBL turn<>(SB), RODATA|NOPTR, $8

// starts has permutations that take the first pairs, and by that also what is mirrored
// before them: high-pass samples from -1, low-pass ones from 0, and those after the first
// step from -1. The second half is for rows that begin with a high-pass sample.
DATA starts<>+0(SB)/8, $0x0605040302010000
DATA starts<>+8(SB)/8, $0x0706050403020100
DATA starts<>+16(SB)/8, $0x0605040302010001
DATA starts<>+24(SB)/8, $0
DATA starts<>+32(SB)/8, $0x0605040302010001
DATA starts<>+40(SB)/8, $0x0605040302010000
DATA starts<>+48(SB)/8, $0x0605040302010002
DATA starts<>+56(SB)/8, $0
GLOBL starts<>(SB), RODATA|NOPTR, $64

// ACROSS loads what both functions begin with: the first pairs to Y0 and Y2, and to Y1
// the high-pass samples from -1. R8 stays at the permutations. BX is what SI, now moved,
// and the start of the row are off by for rows that begin with a high-pass sample.
#define ACROSS \
	MOVQ      dst+0(FP), DI            \
	MOVQ      lo+8(FP), SI             \
	MOVQ      hi+16(FP), DX            \
	MOVQ      blocks+24(FP), CX        \
	SHLQ      $3, CX                   \
	MOVQ      odd+32(FP), BX           \
	MOVQ      BX, AX                   \
	SHLQ      $5, AX                   \
	LEAQ      starts<>(SB), R8         \
	ADDQ      AX, R8                   \
	VPMOVZXBD turn<>(SB), Y11          \
	VPMOVZXBD 0(R8), Y1                \
	VPMOVZXBD 8(R8), Y2                \
	VMOVDQU   (DX), Y0                 \
	VPERMD    Y0, Y1, Y1               \
	VPERMD    (SI), Y2, Y2             \
	SHLQ      $2, BX                   \
	SUBQ      BX, SI                   \
	XORQ      AX, AX

// NEXT leaves in OUT the elements that begin one before those of CUR. LAST has the ones
// of the vector before, turned, and gets those of this one.
#define NEXT(LAST, CUR, OUT) \
	VPERMD   CUR, Y11, CUR            \
	VPBLENDD $1, LAST, CUR, OUT       \
	VMOVDQA  CUR, LAST

// PAIRS writes the pairs of Y3 and Y4.
#define PAIRS \
	VPUNPCKLDQ Y4, Y3, Y0        \
	VPUNPCKHDQ Y4, Y3, Y1        \
	VPERM2I128 $0x20, Y1, Y0, Y3 \
	VPERM2I128 $0x31, Y1, Y0, Y4 \
	VMOVDQU    Y3, (DI)(AX*8)    \
	VMOVDQU    Y4, 32(DI)(AX*8)

// func across53AVX2(dst, lo, hi *int32, blocks, odd int)
TEXT ·across53AVX2(SB), NOSPLIT, $0-40
	ACROSS
	SUBQ     BX, DI
	SUBQ     $8, DI
	VPCMPEQD Y15, Y15, Y15
	VPSRLD   $31, Y15, Y15
	VPSLLD   $1, Y15, Y15
	JMP      pairs

loop:
	VMOVDQU (DX)(AX*4), Y0
	VMOVDQU -4(DX)(AX*4), Y1
	VMOVDQU (SI)(AX*4), Y2

pairs:
	VPADDD  Y1, Y0, Y0
	VPADDD  Y15, Y0, Y0
	VPSRAD  $2, Y0, Y0
	VPSUBD  Y0, Y2, Y2 // low-pass samples, done
	VMOVDQA Y2, Y5
	NEXT(Y8, Y2, Y3)
	VPADDD  Y3, Y5, Y4
	VPSRAD  $1, Y4, Y4
	VPADDD  Y1, Y4, Y4 // high-pass ones from i-1
	PAIRS
	ADDQ    $8, AX
	CMPQ    AX, CX
	JLT     loop
	VZEROUPPER
	RET

// func across97AVX2(dst, lo, hi *float32, blocks, odd int, f *[4]float32)
//
// It takes two steps at a time. With all four, so many instructions would wait for others
// that the CPU could not look ahead far enough. dst has what comes in between, for each
// eight pairs a vector of low-pass and one of high-pass samples from i-1.
TEXT ·across97AVX2(SB), NOSPLIT, $0-48
	ACROSS
	MOVQ         f+40(FP), R9
	VBROADCASTSS 0(R9), Y12
	VBROADCASTSS 4(R9), Y13
	VBROADCASTSS 8(R9), Y14
	VBROADCASTSS 12(R9), Y15
	VADDPS       Y1, Y0, Y0
	VMULPS       Y12, Y0, Y0
	VADDPS       Y2, Y0, Y2
	VPMOVZXBD    16(R8), Y5
	VPERMD       Y2, Y5, Y5
	VPERMD       Y2, Y11, Y8
	JMP          first

steps12:
	VMOVUPS (DX)(AX*4), Y0
	VMOVUPS -4(DX)(AX*4), Y1
	VADDPS  Y1, Y0, Y0
	VMULPS  Y12, Y0, Y0
	VADDPS  (SI)(AX*4), Y0, Y2
	VMOVAPS Y2, Y3
	NEXT(Y8, Y3, Y5)

first:
	VADDPS  Y5, Y2, Y3
	VMULPS  Y13, Y3, Y3
	VADDPS  Y1, Y3, Y3
	VMOVUPS Y5, (DI)(AX*8)
	VMOVUPS Y3, 32(DI)(AX*8)
	ADDQ    $8, AX
	CMPQ    AX, CX
	JLT     steps12

	MOVQ DI, SI
	SUBQ BX, DI
	SUBQ $16, DI
	XORQ AX, AX

steps34:
	VMOVUPS 32(SI)(AX*8), Y1
	VMOVAPS Y1, Y2
	NEXT(Y9, Y2, Y6)
	VADDPS  Y6, Y1, Y1
	VMULPS  Y14, Y1, Y1
	VADDPS  (SI)(AX*8), Y1, Y2 // low-pass samples from i-1, done
	VMOVAPS Y2, Y5
	NEXT(Y10, Y5, Y3)
	VADDPS  Y3, Y2, Y4
	VMULPS  Y15, Y4, Y4
	VADDPS  Y6, Y4, Y4 // high-pass ones from i-2
	PAIRS
	ADDQ    $8, AX
	CMPQ    AX, CX
	JLT     steps34
	VZEROUPPER
	RET

// turns has permutations like those of starts, for vectors of 16.
DATA turns<>+0(SB)/8, $0x0605040302010000
DATA turns<>+8(SB)/8, $0x0e0d0c0b0a090807
DATA turns<>+16(SB)/8, $0x0706050403020100
DATA turns<>+24(SB)/8, $0x0f0e0d0c0b0a0908
DATA turns<>+32(SB)/8, $0x0605040302010001
DATA turns<>+40(SB)/8, $0x0e0d0c0b0a090807
DATA turns<>+48(SB)/8, $0
DATA turns<>+56(SB)/8, $0
DATA turns<>+64(SB)/8, $0x0605040302010001
DATA turns<>+72(SB)/8, $0x0e0d0c0b0a090807
DATA turns<>+80(SB)/8, $0x0605040302010000
DATA turns<>+88(SB)/8, $0x0e0d0c0b0a090807
DATA turns<>+96(SB)/8, $0x0605040302010002
DATA turns<>+104(SB)/8, $0x0e0d0c0b0a090807
DATA turns<>+112(SB)/8, $0
DATA turns<>+120(SB)/8, $0
GLOBL turns<>(SB), RODATA|NOPTR, $128

// zip merges the lower and the upper halves of two vectors of 16.
DATA zip<>+0(SB)/8, $0x1303120211011000
DATA zip<>+8(SB)/8, $0x1707160615051404
DATA zip<>+16(SB)/8, $0x1b0b1a0a19091808
DATA zip<>+24(SB)/8, $0x1f0f1e0e1d0d1c0c
GLOBL zip<>(SB), RODATA|NOPTR, $32

// func across97AVX512(dst, lo, hi *float32, blocks, odd int, f *[4]float32)
//
// The four steps at once, for 16 pairs. Z8 to Z10 have the results of the first three
// for the pairs before.
TEXT ·across97AVX512(SB), NOSPLIT, $0-48
	MOVQ         dst+0(FP), DI
	MOVQ         lo+8(FP), SI
	MOVQ         hi+16(FP), DX
	MOVQ         blocks+24(FP), CX
	SHLQ         $4, CX
	MOVQ         odd+32(FP), BX
	MOVQ         f+40(FP), R9
	VBROADCASTSS 0(R9), Z12
	VBROADCASTSS 4(R9), Z13
	VBROADCASTSS 8(R9), Z14
	VBROADCASTSS 12(R9), Z15
	VPMOVZXBD    zip<>+0(SB), Z16
	VPMOVZXBD    zip<>+16(SB), Z17
	LEAQ         turns<>(SB), R8
	MOVQ         BX, AX
	SHLQ         $6, AX
	ADDQ         AX, R8
	VPMOVZXBD    0(R8), Z1
	VPMOVZXBD    16(R8), Z2
	VPMOVZXBD    32(R8), Z5
	VMOVUPS      (DX), Z0
	VPERMPS      Z0, Z1, Z1
	VPERMPS      (SI), Z2, Z2
	SHLQ         $2, BX
	SUBQ         BX, SI
	SUBQ         BX, DI
	SUBQ         $16, DI
	XORQ         AX, AX
	VADDPS       Z1, Z0, Z0
	VMULPS       Z12, Z0, Z0
	VADDPS       Z2, Z0, Z2
	VPERMPS      Z2, Z5, Z3
	JMP          first

loop:
	VMOVUPS (DX)(AX*4), Z0
	VMOVUPS -4(DX)(AX*4), Z1
	VADDPS  Z1, Z0, Z0
	VMULPS  Z12, Z0, Z0
	VADDPS  (SI)(AX*4), Z0, Z2 // low-pass samples after the first step
	VALIGND $15, Z8, Z2, Z3

first:
	VMOVAPS   Z2, Z8
	VADDPS    Z3, Z2, Z4
	VMULPS    Z13, Z4, Z4
	VADDPS    Z1, Z4, Z4       // high-pass ones from i-1 after the second
	VALIGND   $15, Z9, Z4, Z5
	VMOVAPS   Z4, Z9
	VADDPS    Z5, Z4, Z6
	VMULPS    Z14, Z6, Z6
	VADDPS    Z3, Z6, Z6       // low-pass ones from i-1, done
	VALIGND   $15, Z10, Z6, Z7
	VMOVAPS   Z6, Z10
	VADDPS    Z7, Z6, Z0
	VMULPS    Z15, Z0, Z0
	VADDPS    Z5, Z0, Z0       // high-pass ones from i-2, done
	VMOVAPS   Z7, Z1
	VPERMT2PS Z0, Z16, Z7
	VPERMT2PS Z0, Z17, Z1
	VMOVUPS   Z7, (DI)(AX*8)
	VMOVUPS   Z1, 64(DI)(AX*8)
	ADDQ      $16, AX
	CMPQ      AX, CX
	JLT       loop
	VZEROUPPER
	RET

// func lift97AVX512(r0, r1, r2, r3, r4, r5 *float32, n int, f *[4]float32)
TEXT ·lift97AVX512(SB), NOSPLIT, $0-64
	MOVQ         r0+0(FP), R8
	MOVQ         r1+8(FP), R9
	MOVQ         r2+16(FP), R10
	MOVQ         r3+24(FP), R11
	MOVQ         r4+32(FP), R12
	MOVQ         r5+40(FP), R13
	MOVQ         n+48(FP), CX
	MOVQ         f+56(FP), DX
	VBROADCASTSS 0(DX), Z12
	VBROADCASTSS 4(DX), Z13
	VBROADCASTSS 8(DX), Z14
	VBROADCASTSS 12(DX), Z15
	XORQ         AX, AX

loop:
	VMOVUPS (R11)(AX*4), Z3
	VADDPS  (R13)(AX*4), Z3, Z0
	VMULPS  Z12, Z0, Z0
	VADDPS  (R12)(AX*4), Z0, Z4
	VMOVUPS (R10)(AX*4), Z2
	VADDPS  Z4, Z2, Z0
	VMULPS  Z13, Z0, Z0
	VADDPS  Z3, Z0, Z3
	VMOVUPS (R9)(AX*4), Z1
	VADDPS  Z3, Z1, Z0
	VMULPS  Z14, Z0, Z0
	VADDPS  Z2, Z0, Z2
	VADDPS  (R8)(AX*4), Z2, Z0
	VMULPS  Z15, Z0, Z0
	VADDPS  Z1, Z0, Z1
	VMOVUPS Z1, (R9)(AX*4)
	VMOVUPS Z2, (R10)(AX*4)
	VMOVUPS Z3, (R11)(AX*4)
	VMOVUPS Z4, (R12)(AX*4)
	ADDQ    $16, AX
	CMPQ    AX, CX
	JLT     loop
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

#define NOTHING(V)
#define STEPY(V) VBROADCASTSS cell_step(BX), Y1
#define STEPZ(V) VBROADCASTSS cell_step(BX), Z1
#define SCALEY(V) VCVTDQ2PS V, V; VMULPS Y1, V, V
#define SCALEZ(V) VCVTDQ2PS V, V; VMULPS Z1, V, V

// func gatherIntsAVX2(dst *int32, words *int16, cells *cell, n, y int)
TEXT ·gatherIntsAVX2(SB), NOSPLIT, $0-40
	GATHER(Y0, 8, NOTHING, NOTHING)

// func gatherFloatsAVX2(dst *int32, words *int16, cells *cell, n, y int)
TEXT ·gatherFloatsAVX2(SB), NOSPLIT, $0-40
	GATHER(Y0, 8, STEPY, SCALEY)

// func gatherIntsAVX512(dst *int32, words *int16, cells *cell, n, y int)
TEXT ·gatherIntsAVX512(SB), NOSPLIT, $0-40
	GATHER(Z0, 16, NOTHING, NOTHING)

// func gatherFloatsAVX512(dst *int32, words *int16, cells *cell, n, y int)
TEXT ·gatherFloatsAVX512(SB), NOSPLIT, $0-40
	GATHER(Z0, 16, STEPZ, SCALEZ)
