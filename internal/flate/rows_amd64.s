//go:build !purego

#include "go_asm.h"
#include "textflag.h"

// GROUP compares 64 bytes at offset R14 of the rows at SI and DI and sets AX to those that
// differ.
#define GROUP \
VMOVDQU (SI)(R14*1), Y0                \
	VMOVDQU 32(SI)(R14*1), Y1      \
	VPCMPEQB (DI)(R14*1), Y0, Y2   \
	VPCMPEQB 32(DI)(R14*1), Y1, Y3 \
	VPMOVMSKB Y2, AX               \
	VPMOVMSKB Y3, BX               \
	SHLQ    $32, BX                \
	ORQ     BX, AX                 \
	XORQ    $-1, AX

// LIST lists the bytes in AX, at least one.
#define LIST(MORE) \
VPSUBB (DI)(R14*1), Y0, Y0            \
	VPSUBB  32(DI)(R14*1), Y1, Y1 \
	VMOVDQU Y0, diff-64(SP)       \
	VMOVDQU Y1, diff-32(SP)       \
	POPCNTQ AX, CX                \
	LEAL    1(R11)(R14*1), R15    \ // position of the first byte
MORE:                                 \
	TZCNTQ  AX, BX                \
	BLSRQ   AX, AX                \
	MOVBLZX diff-64(SP)(BX*1), DX \
	ADDL    R15, BX               \
	MOVL    BX, 0(R8)(R10*4)      \
	MOVB    DX, 0(R9)(R10*1)      \
	TZCNTQ  AX, BX                \
	BLSRQ   AX, AX                \
	MOVBLZX diff-64(SP)(BX*1), DX \
	ADDL    R15, BX               \
	MOVL    BX, 4(R8)(R10*4)      \
	MOVB    DX, 1(R9)(R10*1)      \
	TZCNTQ  AX, BX                \
	BLSRQ   AX, AX                \
	MOVBLZX diff-64(SP)(BX*1), DX \
	ADDL    R15, BX               \
	MOVL    BX, 8(R8)(R10*4)      \
	MOVB    DX, 2(R9)(R10*1)      \
	TZCNTQ  AX, BX                \
	BLSRQ   AX, AX                \
	MOVBLZX diff-64(SP)(BX*1), DX \
	ADDL    R15, BX               \
	MOVL    BX, 12(R8)(R10*4)     \
	MOVB    DX, 3(R9)(R10*1)      \
	ADDQ    $4, R10               \
	SUBQ    $4, CX                \
	JGT     MORE                  \
	ADDQ    CX, R10

// func scanAVX2(cur *byte, stride, count int, pos *uint32, val *uint8, n, at int) (listed, done int)
TEXT ·scanAVX2(SB), NOSPLIT, $80-72
	MOVQ cur+0(FP), SI
	MOVQ stride+8(FP), R12
	MOVQ SI, DI
	SUBQ R12, DI
	MOVQ pos+24(FP), R8
	MOVQ val+32(FP), R9
	MOVQ n+40(FP), R10
	MOVQ at+48(FP), R11
	LEAQ -1(R12), R13
	ANDQ $-64, R13 // offset of the last group
	MOVQ count+16(FP), AX
	MOVQ AX, left-80(SP)
	MOVL R12, CX
	NEGL CX
	MOVQ $-1, AX
	SHRXQ CX, AX, AX // its bytes that belong to the row
	MOVQ AX, valid-72(SP)
	PCALIGN $32

row:
	MOVL R11, (R8)(R10*4)
	MOVB $const_tagUp, (R9)(R10*1)
	INCQ R10
	XORL R14, R14
	CMPQ R14, R13
	JEQ  end

group:
	GROUP
	JNE  busy

next:
	ADDQ $64, R14
	CMPQ R14, R13
	JNE  group

end:
	GROUP
	ANDQ valid-72(SP), AX
	JNE  busyEnd

done:
	ADDQ R12, SI
	ADDQ R12, DI
	LEAQ 1(R11)(R12*1), R11
	DECQ left-80(SP)
	JEQ  out
	CMPQ R10, $const_partLimit
	JLE  row

out:
	MOVQ R10, listed+56(FP)
	MOVQ count+16(FP), AX
	SUBQ left-80(SP), AX
	MOVQ AX, done+64(FP)
	VZEROUPPER
	RET

busy:
	LIST(more)
	JMP  next

busyEnd:
	LIST(moreEnd)
	JMP  done

#define FLUSH \
MOVQ R8, (DI)            \
	MOVL    R9, AX   \
	SHRL    $3, AX   \
	ADDQ    AX, DI   \
	MOVL    R9, AX   \
	ANDL    $-8, AX  \
	SHRXQ   AX, R8, R8 \
	ANDL    $7, R9

// func writeBMI2(s *sparseEncoder, out unsafe.Pointer, pos *uint32, val *uint8, n int) int
//
//	R8, R9   bits and their number
//	R10      position of the last byte
//	R11, R15 sums
//	R12      s
//	R13, R14 ends of the lists of positions and bytes
//	CX       number of the current one, counted up to zero
TEXT ·writeBMI2(SB), NOSPLIT, $0-48
	MOVQ s+0(FP), R12
	MOVQ out+8(FP), DI
	MOVQ pos+16(FP), R13
	MOVQ val+24(FP), R14
	MOVQ n+32(FP), CX
	MOVQ sparseEncoder_buf(R12), R8
	MOVQ sparseEncoder_n(R12), R9
	MOVQ sparseEncoder_last(R12), R10
	MOVQ sparseEncoder_sum(R12), R11
	MOVQ sparseEncoder_weighted(R12), R15
	LEAQ (R13)(CX*4), R13
	ADDQ CX, R14
	NEGQ CX
	PCALIGN $32

next:
	MOVL    (R13)(CX*4), AX
	MOVBLZX (R14)(CX*1), BX
	MOVQ    AX, DX
	SUBQ    R10, DX
	MOVQ    AX, R10
	CMPQ    DX, sparseEncoder_most(R12)
	JGT     far

near:
	ADDQ    BX, R11
	IMULQ   BX, AX
	ADDQ    AX, R15
	MOVQ    sparseEncoder_skip(R12)(DX*8), SI
	MOVBLZX sparseEncoder_skipBits(R12)(DX*1), DX
	MOVWLZX sparseEncoder_byte(R12)(BX*2), AX
	MOVBLZX sparseEncoder_byteBits(R12)(BX*1), BX
	SHLXQ   DX, AX, AX
	ORQ     AX, SI
	ADDL    BX, DX
	SHLXQ   R9, SI, SI
	ORQ     SI, R8
	ADDL    DX, R9
	FLUSH
	INCQ    CX
	JNE     next
	MOVQ    R8, sparseEncoder_buf(R12)
	MOVQ    R9, sparseEncoder_n(R12)
	MOVQ    R10, sparseEncoder_last(R12)
	MOVQ    R11, sparseEncoder_sum(R12)
	MOVQ    R15, sparseEncoder_weighted(R12)
	SUBQ    out+8(FP), DI
	MOVQ    DI, ret+40(FP)
	RET

far:
	// Go part of the way.
	MOVQ    sparseEncoder_most(R12), SI
	SUBQ    SI, DX
	INCQ    DX
	MOVBLZX sparseEncoder_skipBits(R12)(SI*1), AX
	MOVQ    sparseEncoder_skip(R12)(SI*8), SI
	SHLXQ   R9, SI, SI
	ORQ     SI, R8
	ADDL    AX, R9
	FLUSH
	MOVQ    R10, AX
	CMPQ    DX, sparseEncoder_most(R12)
	JGT     far
	JMP     near
