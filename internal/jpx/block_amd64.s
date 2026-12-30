//go:build !purego

#include "go_asm.h"
#include "textflag.h"

// Code-blocks are decoded as in block.go, whose types explain the masks and flags.
// Registers in all passes:
//
//	R8, R9   A and C, with the 16 bits the standard compares on top
//	R10      coefficients of the word that are still to be coded
//	R15      the one being coded
//	R11      flags of the word's first column
//	R12, R13 the coder and the tables
//	R14      the flags around the coefficient
//
// AX, BX, CX, DX, SI, DI, and BP are free between symbols. The refinement pass differs.

DATA sizes<>+0(SB)/8, $0xffff000000000000
GLOBL sizes<>(SB), RODATA|NOPTR, $8
DATA known<>+0(SB)/8, $0x0000ffffffffffff
GLOBL known<>(SB), RODATA|NOPTR, $8
DATA row0<>+0(SB)/8, $0x1111111111111111
GLOBL row0<>(SB), RODATA|NOPTR, $8
DATA row3<>+0(SB)/8, $0x8888888888888888
GLOBL row3<>(SB), RODATA|NOPTR, $8

// STEP decodes a symbol with the state in AX, which it updates, and leaves it in bit 0
// of DI. FILL has to follow if the zero flag is set.
#define STEP \
RORXQ $1, R8, BP                                 \
	MOVWLZX AX, CX                           \
	MOVQ    AX, DX                           \
	ANDQ    sizes<>(SB), DX                  \ // Qe
	MOVQ    (blockTables_next+0)(R13)(CX*1), SI \
	MOVQ    (blockTables_next+8)(R13)(CX*1), CX \
	CMPQ    BP, DX                           \
	SBBL    BP, BP                           \ // -1 if A - Qe is below Qe
	SUBQ    DX, R8                           \
	MOVQ    R9, DI                           \
	SUBQ    DX, DI                           \ // carry if C is below Qe
	CMOVQCS DX, R8                           \
	CMOVQCC DI, R9                           \
	ADCL    $0, BP                           \ // zero for the more probable symbol
	CMOVQNE CX, SI                           \
	RORXQ   $47, AX, DI                      \
	LZCNTQ  R8, DX                           \ // zero if A is still large enough
	CMOVQNE SI, AX                           \ // which also keeps the state
	SHLXQ   DX, R8, R8                       \
	SHLXQ   DX, R9, R9                       \
	XORL    BP, DI                           \
	TESTQ   known<>(SB), R9 // zero once the mark has reached the compared bits

// SYMBOL decodes a symbol with the context in BX and leaves it in bit 0 of DI.
#define SYMBOL(FILL, FILLED) \
MOVQ (coder_arith+arith_states)(R12)(BX*8), AX         \
	STEP                                           \
	MOVQ    AX, (coder_arith+arith_states)(R12)(BX*8) \
	JEQ     FILL                                   \
FILLED:

#define ENTER \
MOVQ t+0(FP), R12                           \
	LEAQ    ·tables(SB), R13            \
	MOVQ    (coder_arith+arith_a)(R12), R8 \
	MOVQ    (coder_arith+arith_c)(R12), R9 \
	TESTQ   known<>(SB), R9             \
	JNE     2(PC)                       \
	CALL    fill<>(SB)

#define LEAVE \
MOVQ R8, (coder_arith+arith_a)(R12)         \
	MOVQ    R9, (coder_arith+arith_c)(R12) \
	VZEROUPPER                          \
	RET


// ACROSS sets S to the neighbors in the same row of the significant coefficients in the
// four words at AT, which come before and after BEFORE and AFTER, and leaves those words
// in Y5.
#define ACROSS(BEFORE, AT, AFTER, S) \
VMOVDQU AT, Y5             \
	VPSLLQ  $4, Y5, S  \
	VPSRLQ  $4, Y5, Y6 \
	VPOR    Y6, S, S   \
	VMOVDQU BEFORE, Y6 \
	VPSRLQ  $60, Y6, Y6 \
	VPOR    Y6, S, S   \
	VMOVDQU AFTER, Y6  \
	VPSLLQ  $60, Y6, Y6 \
	VPOR    Y6, S, S

// CONTEXT sets BX to the context for the significance of coefficient R15.
#define CONTEXT \
MOVL R15, BX                                            \
	SHRL    $2, BX                                  \
	MOVBLZX blockTables_row3(R13)(R15*1), CX        \
	MOVL    (R11)(BX*8), R14                        \
	SHRXL   CX, R14, R14                            \
	MOVL    R14, BX                                 \
	ANDL    $0x1ff, BX                              \
	MOVBLZX (coder_arith+arith_zero)(R12)(BX*1), BX


// NEWS tells the neighbors of coefficient R15 that it is significant and sets BX to the
// context of its sign.
#define NEWS \
MOVL R15, BX                                                    \
	SHRL    $2, BX                                          \
	MOVBLZX blockTables_row3(R13)(R15*1), CX                \
	LEAQ    (R11)(BX*8), SI                                 \
	MOVL    4(SI), DX                                       \
	SHRXL   CX, DX, DX                                      \
	SHRL    $1, DX                                          \
	ANDL    $0x55, DX                                       \
	ANDL    $0xaa, R14                                      \
	ORL     DX, R14                                         \ // the index for the sign
	MOVBLZX blockTables_sign(R13)(R14*1), BX                \
	MOVL    $8, AX                                          \
	SHLXL   CX, AX, AX                                      \
	ORL     AX, 8(SI)                                       \
	ADDL    AX, AX                                          \
	ORL     AX, (SI)                                        \
	ADDL    AX, AX                                          \
	ORL     AX, -8(SI)                                      \
	MOVL    R15, DX                                         \
	ANDL    $3, DX                                          \
	SHLL    $4, DX                                          \
	MOVL    (coder_arith+arith_edges+edge_bits)(R12)(DX*1), AX \
	ADDQ    (coder_arith+arith_edges+edge_away)(R12)(DX*1), SI \
	ORL     AX, 8(SI)                                       \
	ADDL    AX, AX                                          \
	ORL     AX, (SI)                                        \
	ADDL    AX, AX                                          \
	ORL     AX, -8(SI)


// VALUE stores coefficient R15 and tells its neighbors the sign that SYMBOL decoded.
#define VALUE \
XORB blockTables_flip(R13)(R14*1), DI                                            \
	ANDL    $1, DI                                          \
	MOVL    DI, AX                                          \
	SHLL    $31, AX                                         \
	ORL     one+8(FP), AX                                   \
	MOVQ    coef-40(SP), DX                                 \
	MOVL    AX, (DX)(R15*4)                                 \
	MOVL    R15, BX                                         \
	SHRL    $2, BX                                          \
	MOVBLZX blockTables_row3(R13)(R15*1), CX                \
	LEAQ    (R11)(BX*8), SI                                 \
	LEAL    (DI*8), AX                                      \
	SHLXL   CX, AX, AX                                      \
	ORL     AX, 12(SI)                                      \
	ADDL    AX, AX                                          \
	ORL     AX, 4(SI)                                       \
	ADDL    AX, AX                                          \
	ORL     AX, -4(SI)                                      \
	MOVL    R15, DX                                         \
	ANDL    $3, DX                                          \
	SHLL    $4, DX                                          \
	NEGL    DI                                              \
	ANDL    (coder_arith+arith_edges+edge_bits)(R12)(DX*1), DI \
	ADDL    DI, DI                                          \
	ADDQ    (coder_arith+arith_edges+edge_away)(R12)(DX*1), SI \
	ORL     DI, 4(SI)


// SPREAD ends a word: it stores the significant coefficients and tells the words that
// come later in the pass which of their coefficients have a new neighbor.
#define SPREAD \
MOVQ word-48(SP), SI                              \
	MOVQ    c-8(SP), CX                       \
	MOVQ    (SI), DX                          \
	MOVQ    CX, (SI)                          \
	ANDNQ   CX, DX, DX                        \ // what is new
	RORXQ   $60, DX, AX                       \
	ANDL    $15, AX                           \ // in the last column
	LEAL    (AX)(AX*1), CX                    \
	RORXL   $1, AX, BX                        \
	ORL     CX, AX                            \
	ORL     BX, AX                            \
	ANDL    $15, AX                           \
	ORQ     AX, (coder_near-coder_sig+8)(SI)  \
	SHRQ    $3, DX                            \
	ANDQ    row0<>(SB), DX                    \ // in the last row
	MOVQ    coder_pitch(R12), BX              \
	LEAQ    (coder_near-coder_sig)(SI)(BX*8), SI \
	MOVQ    DX, AX                            \
	SHLQ    $60, AX                           \
	ORQ     AX, -8(SI)                        \
	MOVQ    DX, AX                            \
	MOVQ    DX, CX                            \
	SHLQ    $4, AX                            \
	SHRQ    $4, CX                            \
	ORQ     DX, AX                            \
	ORQ     CX, AX                            \
	ORQ     AX, (SI)                          \
	SHRQ    $60, DX                           \
	ORQ     DX, 8(SI)

// Locals of the passes over words, whose names stand for:
//
//	c       significant coefficients of the word
//	valid   coefficients the word has
//	seen    those coded in this pass
//	runs    columns that are coded as one
//	coef    where the word's coefficients are
//	word    where it is in coder.sig
//	words   how many are left in the stripe
//	stripes how many are left
//	rows    valid for the words of a stripe but the last one
//	last    valid for that

// fill reads more bytes into C once some of the compared bits are missing. It leaves DI
// and R8 to R15 alone, but for C.
TEXT fill<>(SB), NOSPLIT|NOFRAME, $0-0
	TZCNTQ  R9, CX // the mark
	BLSRQ   R9, R9
	MOVQ    (coder_arith+arith_pos)(R12), BX
	MOVQ    (coder_arith+arith_src+8)(R12), DX
	SUBQ    $8, DX // the last bytes are ones, like all that would follow
	CMPQ    BX, DX
	CMOVQGT DX, BX
	MOVQ    (coder_arith+arith_src)(R12), SI
	MOVBEQ  (SI)(BX*1), AX
	MOVL    CX, SI
	ANDL    $-8, SI // bits to read
	MOVL    SI, DX
	SHRL    $3, DX
	ADDQ    DX, BX
	MOVQ    BX, (coder_arith+arith_pos)(R12)
	NEGL    SI
	SHRXQ   SI, AX, AX
	LEAQ    1(AX)(AX*1), AX // with a new mark
	ANDL    $7, CX
	SHLXQ   CX, AX, AX
	ADDQ    AX, R9
	RET

// near sets coder.near from coder.sig.
TEXT near<>(SB), NOSPLIT|NOFRAME, $0-0
	MOVQ         coder_pitch(R12), DX
	SHLQ         $3, DX
	LEAQ         (coder_sig+8)(R12)(DX*1), SI
	MOVQ         coder_stripes(R12), CX
	IMULQ        DX, CX
	ADDQ         SI, CX // the end
	MOVQ         DX, BX
	NEGQ         BX
	VPBROADCASTQ coder_below(R12), Y4
	VPBROADCASTQ row0<>(SB), Y7
	VPBROADCASTQ row3<>(SB), Y8
	VPAND        Y8, Y4, Y4

loop:
	ACROSS(-8(SI), (SI), 8(SI), Y0)
	VPOR    Y0, Y5, Y2
	VPADDQ  Y2, Y2, Y3
	VPANDN  Y3, Y7, Y3
	VPOR    Y3, Y0, Y0
	VPSRLQ  $1, Y2, Y3
	VPANDN  Y3, Y8, Y3
	VPOR    Y3, Y0, Y0
	ACROSS(-8(SI)(BX*1), (SI)(BX*1), 8(SI)(BX*1), Y2)
	VPOR    Y5, Y2, Y2
	VPSRLQ  $3, Y2, Y2
	VPAND   Y7, Y2, Y2
	VPOR    Y2, Y0, Y0
	ACROSS(-8(SI)(DX*1), (SI)(DX*1), 8(SI)(DX*1), Y2)
	VPOR    Y5, Y2, Y2
	VPSLLQ  $3, Y2, Y2
	VPAND   Y4, Y2, Y2
	VPOR    Y2, Y0, Y0
	VMOVDQU Y0, (coder_near-coder_sig)(SI)
	ADDQ    $32, SI
	CMPQ    SI, CX
	JCS     loop
	VZEROUPPER
	RET

// func symbolAVX2(t *coder, context int) uint
TEXT ·symbolAVX2(SB), NOSPLIT, $8-24
	ENTER
	MOVQ context+8(FP), BX
	SYMBOL(fill1, filled1)
	ANDL $1, DI
	MOVQ DI, ret+16(FP)
	LEAVE

fill1:
	CALL fill<>(SB)
	JMP  filled1

// func significanceAVX2(t *coder, one uint32)
TEXT ·significanceAVX2(SB), NOSPLIT, $88-12
	ENTER
	CALL near<>(SB)
	MOVQ coder_pitch(R12), DX
	LEAQ (coder_sig+8)(R12)(DX*8), SI
	MOVQ SI, word-48(SP)
	LEAQ coder_coef(R12), AX
	MOVQ AX, coef-40(SP)
	MOVQ coder_cols(R12), AX
	LEAQ (coder_flags+8)(R12)(AX*8), R11
	MOVQ coder_stripes(R12), AX
	MOVQ AX, stripes-64(SP)

stripe:
	MOVQ    $-1, AX
	CMPQ    stripes-64(SP), $1
	CMOVQEQ coder_bottom(R12), AX
	MOVQ    AX, rows-72(SP)
	ANDQ    coder_right(R12), AX
	MOVQ    AX, last-80(SP)
	MOVQ    coder_words(R12), AX
	MOVQ    AX, words-56(SP)

word:
	MOVQ    word-48(SP), SI
	MOVQ    rows-72(SP), DX
	CMPQ    words-56(SP), $1
	CMOVQEQ last-80(SP), DX
	MOVQ    (SI), CX
	ANDNQ   (coder_near-coder_sig)(SI), CX, R10
	ANDQ    DX, R10
	JEQ     none
	MOVQ    CX, c-8(SP)
	MOVQ    DX, valid-16(SP)
	MOVQ    R10, seen-24(SP)
	PCALIGN $32

next:
	TZCNTQ R10, R15
	BLSRQ  R10, R10
	CONTEXT
	SYMBOL(fill1, filled1)
	TESTL  $1, DI
	JNE    found
	TESTQ  R10, R10
	JNE    next
	JMP    done

found:
	NEWS
	MOVQ  c-8(SP), CX
	BTSQ  R15, CX
	MOVQ  CX, c-8(SP)
	ANDNQ blockTables_ahead(R13)(R15*8), CX, AX
	ANDQ  valid-16(SP), AX
	ORQ   AX, R10
	ORQ   AX, seen-24(SP)
	SYMBOL(fill2, filled2)
	VALUE
	TESTQ R10, R10
	JNE   next

done:
	SPREAD
	MOVQ word-48(SP), SI
	MOVQ seen-24(SP), AX
	MOVQ AX, (coder_seen-coder_sig)(SI)

none:
	ADDQ $8, word-48(SP)
	ADDQ $128, R11
	ADDQ $256, coef-40(SP)
	DECQ words-56(SP)
	JNE  word
	ADDQ $16, word-48(SP)
	ADDQ $16, R11
	DECQ stripes-64(SP)
	JNE  stripe
	LEAVE

fill1:
	CALL fill<>(SB)
	JMP  filled1

fill2:
	CALL fill<>(SB)
	JMP  filled2

// func cleanupAVX2(t *coder, one uint32)
TEXT ·cleanupAVX2(SB), NOSPLIT, $88-12
	ENTER
	CALL near<>(SB)
	MOVQ coder_pitch(R12), DX
	LEAQ (coder_sig+8)(R12)(DX*8), SI
	MOVQ SI, word-48(SP)
	LEAQ coder_coef(R12), AX
	MOVQ AX, coef-40(SP)
	MOVQ coder_cols(R12), AX
	LEAQ (coder_flags+8)(R12)(AX*8), R11
	MOVQ coder_stripes(R12), AX
	MOVQ AX, stripes-64(SP)

stripe:
	MOVQ    $-1, AX
	CMPQ    stripes-64(SP), $1
	CMOVQEQ coder_bottom(R12), AX
	MOVQ    AX, rows-72(SP)
	ANDQ    coder_right(R12), AX
	MOVQ    AX, last-80(SP)
	MOVQ    coder_words(R12), AX
	MOVQ    AX, words-56(SP)

word:
	MOVQ    word-48(SP), SI
	MOVQ    rows-72(SP), DX
	CMPQ    words-56(SP), $1
	CMOVQEQ last-80(SP), DX
	MOVQ    (SI), CX
	MOVQ    CX, c-8(SP)
	ORQ     (coder_seen-coder_sig)(SI), CX
	ANDNQ   DX, CX, R10
	JEQ     none

	// Columns without anything are coded as one if they have four rows.
	ORQ     (coder_near-coder_sig)(SI), CX
	RORXQ   $1, CX, AX
	ORQ     AX, CX
	RORXQ   $2, CX, AX
	ORQ     AX, CX
	RORXQ   $3, DX, AX
	ANDQ    AX, DX
	ANDQ    row0<>(SB), DX
	ANDNQ   DX, CX, CX
	MOVQ    CX, runs-32(SP)
	PCALIGN $32

next:
	TZCNTQ R10, R15
	MOVQ   runs-32(SP), AX
	BTQ    R15, AX
	JCS    run
	BLSRQ  R10, R10
	CONTEXT
	SYMBOL(fill1, filled1)
	TESTL  $1, DI
	JNE    found
	TESTQ  R10, R10
	JNE    next
	JMP    done

found:
	NEWS
	MOVQ  c-8(SP), CX
	BTSQ  R15, CX
	MOVQ  CX, c-8(SP)
	MOVL  R15, AX
	ANDL  $60, AX
	MOVL  $0x11, DX
	SHLXQ AX, DX, DX
	ANDNQ runs-32(SP), DX, DX // not its column and the next one
	MOVQ  DX, runs-32(SP)
	SYMBOL(fill2, filled2)
	VALUE
	TESTQ R10, R10
	JNE   next

done:
	SPREAD

none:
	ADDQ $8, word-48(SP)
	ADDQ $128, R11
	ADDQ $256, coef-40(SP)
	DECQ words-56(SP)
	JNE  word
	ADDQ $16, word-48(SP)
	ADDQ $16, R11
	DECQ stripes-64(SP)
	JNE  stripe
	LEAVE

run:
	// See how many columns without anything are certain to stay so.
	MOVQ    (coder_arith+arith_states+17*8)(R12), BX
	BTQ     $47, BX
	JCS     column
	MOVWLZX BX, CX
	SHRQ    $48, BX
	SHRXQ   R15, AX, SI
	NOTQ    SI
	ANDQ    row0<>(SB), SI
	TZCNTQ  SI, SI // four for each column that can be part of the run
	MOVQ    R8, DX
	BTRQ    $63, DX
	CMPQ    R9, DX
	CMOVQCS R9, DX
	SHRQ    $48, DX
	IMULQ   (blockTables_next+16)(R13)(CX*1), DX
	SHRQ    $32, DX
	SHLL    $2, DX
	CMPQ    DX, SI
	JCS     some

	// All of them.
	SHLQ  $46, BX
	IMULQ SI, BX
	SUBQ  BX, R8
	SUBQ  BX, R9
	LEAL  -1(R15)(SI*1), CX
	MOVQ  $-2, AX
	SHLXQ CX, AX, AX
	ANDQ  AX, R10
	JNE   next
	JMP   done

some:
	SHLQ  $46, BX
	IMULQ DX, BX
	SUBQ  BX, R8
	SUBQ  BX, R9
	ADDL  DX, R15

column:
	MOVL  $17, BX
	SYMBOL(fill3, filled3)
	MOVQ  $-16, AX
	TESTL $1, DI
	JNE   first
	SHLXQ R15, AX, AX
	ANDQ  AX, R10
	JNE   next
	JMP   done

first:
	// Two symbols tell which row has the first one.
	MOVL  $18, BX
	SYMBOL(fill4, filled4)
	ANDL  $1, DI
	LEAL  (R15)(DI*2), R15
	MOVL  $18, BX
	SYMBOL(fill5, filled5)
	ANDL  $1, DI
	ADDL  DI, R15
	MOVQ  $-2, AX
	SHLXQ R15, AX, AX
	ANDQ  AX, R10
	CONTEXT
	JMP   found

fill1:
	CALL fill<>(SB)
	JMP  filled1

fill2:
	CALL fill<>(SB)
	JMP  filled2

fill3:
	CALL fill<>(SB)
	JMP  filled3

fill4:
	CALL fill<>(SB)
	JMP  filled4

fill5:
	CALL fill<>(SB)
	JMP  filled5

// func refinementAVX2(t *coder, half uint32)
//
// Here R15 and BX hold the states of contexts 16 and 15, for coefficients that were
// refined before and for others that have a significant neighbor. R11 is where the word's
// coefficients are, and R14 has those refined for the first time.
TEXT ·refinementAVX2(SB), NOSPLIT, $88-12
	ENTER
	CALL near<>(SB)
	MOVQ coder_pitch(R12), DX
	LEAQ (coder_sig+8)(R12)(DX*8), SI
	MOVQ SI, word-48(SP)
	LEAQ coder_coef(R12), R11
	MOVQ coder_stripes(R12), AX
	MOVQ AX, stripes-64(SP)
	MOVL half+8(FP), AX
	MOVL AX, steps-12(SP)
	NEGL AX
	MOVL AX, steps-16(SP)
	MOVQ (coder_arith+arith_states+15*8)(R12), BX
	MOVQ (coder_arith+arith_states+16*8)(R12), R15

stripe:
	MOVQ coder_words(R12), AX
	MOVQ AX, words-56(SP)

word:
	MOVQ    word-48(SP), SI
	MOVQ    (coder_seen-coder_sig)(SI), R10
	ANDNQ   (SI), R10, R10
	JEQ     none
	MOVQ    (coder_refined-coder_sig)(SI), R14
	MOVQ    R14, AX
	ORQ     R10, AX
	MOVQ    AX, (coder_refined-coder_sig)(SI)
	ANDNQ   R10, R14, R14
	MOVQ    (coder_near-coder_sig)(SI), AX
	ANDNQ   R14, AX, AX
	JNE     alone
	PCALIGN $32

next:
	BLSIQ   R10, AX
	TESTQ   AX, R14
	MOVQ    R15, AX
	CMOVQNE BX, AX
	STEP
	JEQ     fill1

filled1:
	BLSIQ   R10, CX
	TESTQ   CX, R14
	CMOVQNE AX, BX
	CMOVQEQ AX, R15
	TZCNTQ  R10, CX
	ANDL    $1, DI
	MOVL    steps-16(SP)(DI*4), DX
	ADDL    DX, (R11)(CX*4)
	BLSRQ   R10, R10
	JNE     next

none:
	ADDQ $8, word-48(SP)
	ADDQ $256, R11
	DECQ words-56(SP)
	JNE  word
	ADDQ $16, word-48(SP)
	DECQ stripes-64(SP)
	JNE  stripe
	MOVQ BX, (coder_arith+arith_states+15*8)(R12)
	MOVQ R15, (coder_arith+arith_states+16*8)(R12)
	LEAVE

fill1:
	MOVQ AX, state-24(SP)
	MOVQ BX, other-32(SP)
	CALL fill<>(SB)
	MOVQ state-24(SP), AX
	MOVQ other-32(SP), BX
	JMP  filled1

alone:
	// Some have no such neighbor, which takes context 14.
	MOVQ  BX, (coder_arith+arith_states+15*8)(R12)
	MOVQ  R15, (coder_arith+arith_states+16*8)(R12)

more:
	TZCNTQ R10, R15
	BLSRQ  R10, R10
	SHRXQ  R15, R14, BX
	ANDL   $1, BX
	MOVQ   word-48(SP), SI
	MOVQ   (coder_near-coder_sig)(SI), CX
	SHRXQ  R15, CX, CX
	ANDL   BX, CX
	NEGL   BX
	LEAL   16(CX)(BX*2), BX
	SYMBOL(fill2, filled2)
	ANDL   $1, DI
	MOVL   steps-16(SP)(DI*4), AX
	ADDL   AX, (R11)(R15*4)
	TESTQ  R10, R10
	JNE    more
	MOVQ   (coder_arith+arith_states+15*8)(R12), BX
	MOVQ   (coder_arith+arith_states+16*8)(R12), R15
	JMP    none

fill2:
	CALL fill<>(SB)
	JMP  filled2

// columns has shift counts that bring the bits of eight coefficients to the top.
DATA columns<>+0(SB)/8, $0x18191a1b1c1d1e1f
DATA columns<>+8(SB)/8, $0x1011121314151617
DATA columns<>+16(SB)/8, $0x08090a0b0c0d0e0f
DATA columns<>+24(SB)/8, $0x0001020304050607
GLOBL columns<>(SB), RODATA|NOPTR, $32

// weave makes 0, 4, 1, 5, 2, 6, 3, 7 of the elements 0 to 7.
DATA weave<>+0(SB)/8, $0x0703060205010400
GLOBL weave<>(SB), RODATA|NOPTR, $8

// PUT prepares to write words: AX counts those of a stripe, whose masks are at R8, up to
// CX. BX is at their coefficients and DI at the first row they go to.
#define PUT(SIZE) \
	MOVQ      t+0(FP), R12               \
	MOVQ      dst+8(FP), R11             \
	MOVQ      stride+16(FP), R9          \
	MOVQ      words+24(FP), CX           \
	SHLQ      $SIZE, R9                  \
	LEAQ      (R9)(R9*2), R10            \
	MOVQ      coder_words(R12), R13      \
	SHLQ      $8, R13                    \
	MOVQ      coder_pitch(R12), R14      \
	SHLQ      $3, R14                    \
	MOVQ      coder_stripes(R12), DX     \
	LEAQ      (coder_sig+8)(R12)(R14*1), R8 \
	LEAQ      coder_coef(R12), SI        \
	VPMOVZXBD columns<>+0(SB), Y12       \
	VPMOVZXBD columns<>+8(SB), Y13       \
	VPMOVZXBD columns<>+16(SB), Y14      \
	VPMOVZXBD columns<>+24(SB), Y15      \
	VPMOVZXBD weave<>(SB), Y11

// PICK leaves in V the eight coefficients at FROM, with zeros for those whose bit is not
// set in the mask in Y8.
#define PICK(FROM, COUNTS, V) \
	VPSLLVD    COUNTS, Y8, V    \
	VPMASKMOVD FROM, V, V

// INTS makes integers of the coefficients in V.
#define INTS(V, SPARE) \
	VPADDD V, V, SPARE      \
	VPSRLD $2, SPARE, SPARE \
	VPSIGND V, SPARE, V

// FLOATS makes them float32 values and scales them.
#define FLOATS(V, SPARE) \
	VPAND     Y10, V, SPARE \
	VPSIGND   V, SPARE, V   \
	VCVTDQ2PS V, V          \
	VMULPS    Y9, V, V

// WORDS makes integers of them without so many bits at the end as X9 has less one.
#define WORDS(V, SPARE) \
	VPADDD  V, V, SPARE      \
	VPSRLD  X9, SPARE, SPARE \
	VPSIGND V, SPARE, V

#define STORE32(X) \
	VMOVDQU Y0, X(DI)       \
	VMOVDQU Y1, X(DI)(R9*1) \
	VMOVDQU Y2, X(DI)(R9*2) \
	VMOVDQU Y3, X(DI)(R10*1)

#define STORE16(X) \
	VPACKSSDW    Y1, Y0, Y0           \
	VPACKSSDW    Y3, Y2, Y2           \
	VPERMQ       $0xd8, Y0, Y0        \
	VPERMQ       $0xd8, Y2, Y2        \
	VMOVDQU      X0, X(DI)            \
	VEXTRACTI128 $1, Y0, X(DI)(R9*1)  \
	VMOVDQU      X2, X(DI)(R9*2)      \
	VEXTRACTI128 $1, Y2, X(DI)(R10*1)

// HALF writes eight columns, whose masks and coefficients begin at M and C, to four rows
// from X bytes on.
#define HALF(M, C, X, MAKE, STORE) \
	VPBROADCASTD M(R8)(AX*8), Y8        \
	PICK(C(BX), Y12, Y0)                \
	PICK((C+32)(BX), Y13, Y1)           \
	PICK((C+64)(BX), Y14, Y2)           \
	PICK((C+96)(BX), Y15, Y3)           \
	MAKE(Y0, Y4)                        \
	MAKE(Y1, Y4)                        \
	MAKE(Y2, Y4)                        \
	MAKE(Y3, Y4)                        \
	VPUNPCKLDQ  Y1, Y0, Y4              \
	VPUNPCKHDQ  Y1, Y0, Y5              \
	VPUNPCKLDQ  Y3, Y2, Y6              \
	VPUNPCKHDQ  Y3, Y2, Y7              \
	VPUNPCKLQDQ Y6, Y4, Y0              \
	VPUNPCKHQDQ Y6, Y4, Y1              \
	VPUNPCKLQDQ Y7, Y5, Y2              \
	VPUNPCKHQDQ Y7, Y5, Y3              \
	VPERMD      Y0, Y11, Y0             \
	VPERMD      Y1, Y11, Y1             \
	VPERMD      Y2, Y11, Y2             \
	VPERMD      Y3, Y11, Y3             \
	STORE(X)

// func putIntsAVX2(t *coder, dst *int32, stride, words int)
TEXT ·putIntsAVX2(SB), NOSPLIT, $0-32
	PUT(2)

stripe:
	MOVQ SI, BX
	MOVQ R11, DI
	XORQ AX, AX

word:
	HALF(0, 0, 0, INTS, STORE32)
	HALF(4, 128, 32, INTS, STORE32)
	ADDQ $256, BX
	ADDQ $64, DI
	INCQ AX
	CMPQ AX, CX
	JLT  word
	ADDQ R13, SI
	ADDQ R14, R8
	LEAQ (R11)(R9*4), R11
	DECQ DX
	JNE  stripe
	VZEROUPPER
	RET

// func putFloatsAVX2(t *coder, dst *int32, stride, words int, step float32)
TEXT ·putFloatsAVX2(SB), NOSPLIT, $0-36
	PUT(2)
	VBROADCASTSS step+32(FP), Y9
	VPCMPEQD     Y10, Y10, Y10
	VPSRLD       $1, Y10, Y10

stripe:
	MOVQ SI, BX
	MOVQ R11, DI
	XORQ AX, AX

word:
	HALF(0, 0, 0, FLOATS, STORE32)
	HALF(4, 128, 32, FLOATS, STORE32)
	ADDQ $256, BX
	ADDQ $64, DI
	INCQ AX
	CMPQ AX, CX
	JLT  word
	ADDQ R13, SI
	ADDQ R14, R8
	LEAQ (R11)(R9*4), R11
	DECQ DX
	JNE  stripe
	VZEROUPPER
	RET

// func putWordsAVX2(t *coder, dst *int16, stride, words, shift int)
TEXT ·putWordsAVX2(SB), NOSPLIT, $0-40
	PUT(1)
	MOVQ shift+32(FP), AX
	INCQ AX
	VMOVQ AX, X9

stripe:
	MOVQ SI, BX
	MOVQ R11, DI
	XORQ AX, AX

word:
	HALF(0, 0, 0, WORDS, STORE16)
	HALF(4, 128, 16, WORDS, STORE16)
	ADDQ $256, BX
	ADDQ $32, DI
	INCQ AX
	CMPQ AX, CX
	JLT  word
	ADDQ R13, SI
	ADDQ R14, R8
	LEAQ (R11)(R9*4), R11
	DECQ DX
	JNE  stripe
	VZEROUPPER
	RET
