//go:build !purego

#include "textflag.h"

#define I  AX
#define J  BX
#define Y  CX
#define S  DX

// STEP swaps place m of the group, which has x, with place J, and puts the output on BP.
#define STEP(m, x) \
	ADDB x, BL              \
	MOVBLZX (S)(J*1), Y     \
	MOVB x, (S)(J*1)        \
	MOVB CL, m(S)(I*1)      \
	ADDB x, CL              \
	MOVBLZX (S)(Y*1), Y     \
	SHLQ $(8*m), Y          \
	XORQ Y, BP

// CHECK jumps if the swap of place m has changed a later one. It needs the register of place 0.
#define CHECK(m, changed) \
	LEAL -(m+1)(J), R8 \
	SUBB AL, R8        \
	CMPB R8, $(7-m)    \
	JB   changed

// Each of these loads one place and those behind it.
#define LOAD7 MOVBLZX 7(S)(I*1), R15
#define LOAD6 MOVBLZX 6(S)(I*1), R14; LOAD7
#define LOAD5 MOVBLZX 5(S)(I*1), R13; LOAD6
#define LOAD4 MOVBLZX 4(S)(I*1), R12; LOAD5
#define LOAD3 MOVBLZX 3(S)(I*1), R11; LOAD4
#define LOAD2 MOVBLZX 2(S)(I*1), R10; LOAD3
#define LOAD1 MOVBLZX 1(S)(I*1), R9; LOAD2

// func groups(dst, src []byte, s *[256]uint8, j uint8) (n int, last uint8)
TEXT ·groups(SB), NOSPLIT, $8-73
	MOVQ dst_base+0(FP), DI
	MOVQ src_base+24(FP), SI
	MOVQ src_len+32(FP), R8
	MOVQ s+48(FP), S
	MOVBLZX j+56(FP), J
	MOVL $8, I
	SUBQ SI, DI // from the source to the destination
	LEAQ -8(SI)(R8*1), R8
	MOVQ R8, end-8(SP)
	CMPQ SI, R8
	JA   done

loop:
	MOVBLZX (S)(I*1), R8
	LOAD1
	MOVQ (SI), BP
	STEP(0, R8)
	CHECK(0, after0)
step1:
	STEP(1, R9)
	CHECK(1, after1)
step2:
	STEP(2, R10)
	CHECK(2, after2)
step3:
	STEP(3, R11)
	CHECK(3, after3)
step4:
	STEP(4, R12)
	CHECK(4, after4)
step5:
	STEP(5, R13)
	CHECK(5, after5)
step6:
	STEP(6, R14)
	CHECK(6, after6)
step7:
	STEP(7, R15)
	MOVQ BP, (SI)(DI*1)
	ADDQ $8, SI
	ADDB $8, AL
	CMPQ SI, end-8(SP)
	JBE  loop
	JMP  done

after0:
	LOAD1
	JMP step1
after1:
	LOAD2
	JMP step2
after2:
	LOAD3
	JMP step3
after3:
	LOAD4
	JMP step4
after4:
	LOAD5
	JMP step5
after5:
	LOAD6
	JMP step6
after6:
	LOAD7
	JMP step7

done:
	SUBQ src_base+24(FP), SI
	MOVQ SI, n+64(FP)
	MOVB BL, last+72(FP)
	RET
