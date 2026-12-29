//go:build !purego

#include "textflag.h"

// EACH applies OP with the key in K to eight vectors.
#define EACH(OP, K, A, B, C, D, E, F, G, H) \
	OP K, A, A \
	OP K, B, B \
	OP K, C, C \
	OP K, D, D \
	OP K, E, E \
	OP K, F, F \
	OP K, G, G \
	OP K, H, H

// DECRYPT is a whole function that decrypts eight vectors of SIZE bytes at a time, and what
// is left block by block. LOAD fills the vector K with a key. R9 is where the last one is.
#define DECRYPT(LOAD, SIZE, K, A, B, C, D, E, F, G, H) \
	MOVQ dst+0(FP), DI \
	MOVQ src+8(FP), SI \
	MOVQ blocks+16(FP), CX \
	MOVQ keys+24(FP), DX \
	MOVQ rounds+32(FP), R9 \
	SHLQ $4, R9 \
	ADDQ DX, R9 \
	SUBQ $(SIZE/2), CX \
	JLT  rest \
wide: \
	LOAD (DX), K \
	VPXOR (0*SIZE)(SI), K, A \
	VPXOR (1*SIZE)(SI), K, B \
	VPXOR (2*SIZE)(SI), K, C \
	VPXOR (3*SIZE)(SI), K, D \
	VPXOR (4*SIZE)(SI), K, E \
	VPXOR (5*SIZE)(SI), K, F \
	VPXOR (6*SIZE)(SI), K, G \
	VPXOR (7*SIZE)(SI), K, H \
	LEAQ 16(DX), R8 \
round: \
	LOAD (R8), K \
	ADDQ $16, R8 \
	EACH(VAESDEC, K, A, B, C, D, E, F, G, H) \
	CMPQ R8, R9 \
	JB   round \
	LOAD (R9), K \
	EACH(VAESDECLAST, K, A, B, C, D, E, F, G, H) \
	VPXOR (0*SIZE-16)(SI), A, A \
	VPXOR (1*SIZE-16)(SI), B, B \
	VPXOR (2*SIZE-16)(SI), C, C \
	VPXOR (3*SIZE-16)(SI), D, D \
	VPXOR (4*SIZE-16)(SI), E, E \
	VPXOR (5*SIZE-16)(SI), F, F \
	VPXOR (6*SIZE-16)(SI), G, G \
	VPXOR (7*SIZE-16)(SI), H, H \
	VMOVDQU A, (0*SIZE)(DI) \
	VMOVDQU B, (1*SIZE)(DI) \
	VMOVDQU C, (2*SIZE)(DI) \
	VMOVDQU D, (3*SIZE)(DI) \
	VMOVDQU E, (4*SIZE)(DI) \
	VMOVDQU F, (5*SIZE)(DI) \
	VMOVDQU G, (6*SIZE)(DI) \
	VMOVDQU H, (7*SIZE)(DI) \
	ADDQ $(8*SIZE), SI \
	ADDQ $(8*SIZE), DI \
	SUBQ $(SIZE/2), CX \
	JGE  wide \
rest: \
	ADDQ $(SIZE/2), CX \
	JZ   done \
one: \
	VMOVDQU (DX), X8 \
	VPXOR (SI), X8, X0 \
	LEAQ 16(DX), R8 \
oneRound: \
	VAESDEC (R8), X0, X0 \
	ADDQ $16, R8 \
	CMPQ R8, R9 \
	JB   oneRound \
	VAESDECLAST (R9), X0, X0 \
	VPXOR -16(SI), X0, X0 \
	VMOVDQU X0, (DI) \
	ADDQ $16, SI \
	ADDQ $16, DI \
	DECQ CX \
	JNZ  one \
done: \
	VZEROUPPER \
	RET

// func substitute(x uint32) (plain, rotated uint32)
TEXT ·substitute(SB), NOSPLIT, $0-16
	MOVL x+0(FP), AX
	VMOVD AX, X0
	VPSHUFD $0, X0, X0
	VAESKEYGENASSIST $0, X0, X0
	VMOVD X0, AX
	MOVL AX, plain+8(FP)
	VPEXTRD $1, X0, AX
	MOVL AX, rotated+12(FP)
	RET

// func invert(keys *schedule, rounds int)
TEXT ·invert(SB), NOSPLIT, $0-16
	MOVQ keys+0(FP), SI
	MOVQ rounds+8(FP), DI
	SHLQ $4, DI
	ADDQ SI, DI
	VMOVDQU (SI), X0
	VMOVDQU (DI), X1
	VMOVDQU X1, (SI)
	VMOVDQU X0, (DI)

inner:
	ADDQ $16, SI
	SUBQ $16, DI
	VAESIMC (SI), X0
	VAESIMC (DI), X1
	VMOVDQU X1, (SI)
	VMOVDQU X0, (DI)
	CMPQ SI, DI
	JB   inner
	RET

// func decryptAESNI(dst, src *byte, blocks int, keys *schedule, rounds int)
TEXT ·decryptAESNI(SB), NOSPLIT, $0-40
	DECRYPT(VMOVDQU, 16, X8, X0, X1, X2, X3, X4, X5, X6, X7)

// func decryptVAES(dst, src *byte, blocks int, keys *schedule, rounds int)
TEXT ·decryptVAES(SB), NOSPLIT, $0-40
	DECRYPT(VBROADCASTI128, 32, Y8, Y0, Y1, Y2, Y3, Y4, Y5, Y6, Y7)
