//go:build !purego

#include "go_asm.h"
#include "textflag.h"

// Registers that keep their meaning in rowsAVX2:
//
//	SI, BX, CX  next byte to read, bits that wait, highest first, and their number
//	R8, R9      next changes of the row above and of this one
//	R10         number of spans
//	R11         bits before the first pixel of the row
//	DI, DX      list and tables
//	Y1          the end of a row's changes
//
// The change at R9 is one to black if bit 2 of R9 is clear.

// REFILL leaves at least 56 bits.
#define REFILL \
	MOVBEQ (SI), AX \
	SHRXQ  CX, AX, AX \
	ORQ    AX, BX \
	MOVL   CX, AX \
	XORL   $63, AX \
	SHRL   $3, AX \
	ADDQ   AX, SI \
	ORL    $56, CX

// SPAN adds the pixels between the changes at A in the row above and at B in this one.
#define SPAN(A, B) \
	ADDL R11, A \
	ADDL R11, B \
	MOVL R9, list_sides(DI)(R10*4) \
	MOVL A, list_above(DI)(R10*4) \
	MOVL B, list_here(DI)(R10*4)

// TAG adds the pixel that is the tag before a row.
#define TAG \
	MOVL tagAbove-88(SP), AX \
	ADDL R11, AX \
	MOVL AX, list_above(DI)(R10*4) \
	MOVL tagHere-96(SP), AX \
	ADDL R11, AX \
	MOVL AX, list_here(DI)(R10*4) \
	MOVL $const_sideTag, list_sides(DI)(R10*4) \
	INCQ R10

// STEP decodes a change of the row above that moves, or two that have none here. That is like
// a move to the next, except that there is no change. Other codes leave it for elsewhere.
#define STEP \
	MOVQ    BX, R12 \
	MOVQ    BX, AX \
	SHRQ    $(64-const_stepBits), AX \
	MOVBLZX tables_bits(DX)(AX*1), R14 \
	MOVBLZX tables_skip(DX)(AX*1), R13 \
	SHLXQ   R14, BX, BX \
	SUBL    R14, CX \
	VMOVDQU (R8), Y0 \
	VMOVDQU Y0, (R9) \
	LEAQ    (R8)(R13*4), R8 \
	LEAQ    (R9)(R13*4), R9 \
	CMPQ    R8, refEnd-16(SP) \
	JHI     past \
	MOVL    (R8), R15 \
	MOVBLZX tables_kind(DX)(AX*1), BP \
	MOVBLSX tables_move(DX)(AX*1), R14 \
	ADDL    R15, R14 \
	CMPL    BP, $const_kindPass \
	JHI     other \
	CMOVLEQ 4(R8), R14 \
	CMPL    R14, -4(R8) \
	JLT     behind \
	CMPL    R14, 4(R8)(BP*4) \
	JGE     ahead \
	CMPL    R14, -4(R9) \
	JLE     leave \
	MOVL    R14, (R9) \
	SPAN(R15, R14) \
	LEAQ    4(R8)(BP*4), R8 \
	XORL    $const_kindPass, BP \
	LEAQ    (R9)(BP*4), R9 \
	MOVBLZX tables_spans(DX)(AX*1), AX \
	ADDQ    AX, R10

// RUN looks up the code for a run in the table that R13 plus tables_runs is, and passes it.
// It jumps if that is not all of the run.
#define RUN(MORE) \
	MOVQ    BX, AX \
	SHRQ    $55, AX \
	MOVQ    BX, R12 \
	SHRQ    $51, R12 \
	ANDL    $(1<<9-1), R12 \
	MOVWLZX tables_runs(R13)(R12*2), R12 \
	CMPL    AX, $32 \
	MOVWLZX (tables_runs+(2<<9))(R13)(AX*2), AX \
	CMOVLCS R12, AX \
	CMPL    AX, $const_runMore \
	JCC     MORE \
	SHLXQ   AX, BX, BX \
	SUBB    AX, CX \
	SHRL    $8, AX

// REST adds the pixels of a code that is not all of a run to LEN and goes on with the next
// code.
#define REST(LEN, NEXT) \
	CMPL  AX, $const_runFault \
	JEQ   leave \
	SHLXQ AX, BX, BX \
	SUBB  AX, CX \
	SHRL  $8, AX \
	SUBL  $64, AX \
	SHLL  $6, AX \
	ADDL  AX, LEN \
	CMPL  LEN, columns-80(SP) \
	CMOVLGT columns-80(SP), LEN \
	REFILL \
	CMPQ  SI, limit-8(SP) \
	JHI   leave \
	JMP   NEXT

// func rowsAVX2(d *Decoder) (swapped bool)
TEXT ·rowsAVX2(SB), NOSPLIT, $120-9
	MOVQ         d+0(FP), AX
	MOVB         $0, swapped+8(FP)
	MOVQ         Decoder_src(AX), SI
	MOVQ         (Decoder_src+8)(AX), CX
	LEAQ         -8(SI)(CX*1), CX
	MOVQ         CX, limit-8(SP)
	ADDQ         Decoder_pos(AX), SI
	MOVQ         Decoder_buf(AX), BX
	MOVQ         Decoder_n(AX), CX
	CMPQ         CX, $63
	JHI          none
	MOVQ         Decoder_ref(AX), R8
	MOVQ         Decoder_cur(AX), R9
	ADDQ         $(4*const_lead), R8
	ADDQ         $(4*const_lead), R9
	MOVQ         R8, above-24(SP)
	MOVQ         R9, row-32(SP)
	MOVQ         Decoder_nref(AX), R10
	LEAQ         (-4*const_lead)(R8)(R10*4), R10
	MOVQ         R10, refEnd-16(SP)
	MOVQ         Decoder_left(AX), R10
	MOVQ         R10, left-64(SP)
	MOVQ         Decoder_width(AX), R10
	SHLQ         $3, R10
	MOVQ         R10, width-72(SP)
	MOVL         Decoder_tagAbove(AX), R10
	MOVL         R10, tagAbove-88(SP)
	MOVL         Decoder_tagHere(AX), R10
	MOVL         R10, tagHere-96(SP)
	MOVBLZX      Decoder_align(AX), R10
	MOVL         R10, align-112(SP)
	MOVL         Decoder_columns(AX), R10
	MOVL         R10, columns-80(SP)
	VMOVD        R10, X1
	VPBROADCASTD X1, Y1
	MOVQ         Decoder_list(AX), DI
	MOVQ         Decoder_tables(AX), DX
	XORL         R10, R10
	MOVL         $8, R11

row:
	MOVQ SI, src0-40(SP)
	MOVQ BX, buf0-48(SP)
	MOVQ CX, n0-56(SP)
	MOVQ R10, spans0-104(SP)
	TAG
	PCALIGN $64

step:
	REFILL
	CMPQ SI, limit-8(SP)
	JHI  leave
	STEP
	STEP
	STEP
	JMP  step

past:
	// The row ends before the last code of the step, unless that is where it started.
	TESTL   R13, R13
	JNE     finish
	MOVL    (R8), R15
	MOVBLZX tables_kind(DX)(AX*1), BP
	MOVBLSX tables_move(DX)(AX*1), R14
	ADDL    R15, R14
	CMPL    BP, $const_kindPass
	JHI     other
	CMPL    R14, columns-80(SP)
	JGE     finish
	JMP     behind

other:
	CMPL BP, $const_kindHorizontal
	JNE  leave

	// The next two changes, in BP and R14, are given by the runs before them.
	MOVL    (list_here-4)(DI)(R10*4), BP // the last change this row was coded up to
	SUBL    R11, BP
	CMPL    BP, -4(R9)
	CMOVLLT -4(R9), BP
	XORL    R13, R13
	TESTL   BP, BP
	CMOVLLT R13, BP
	MOVL    R9, R13
	ANDL    $4, R13
	SHLL    $9, R13
	ADDQ    DX, R13

run1:
	RUN(more1)
	ADDL AX, BP
	MOVL BP, R14
	NEGQ R13
	LEAQ (2<<10)(R13)(DX*2), R13 // the other color

run2:
	RUN(more2)
	ADDL AX, R14
	CMPL BP, -4(R9)
	JLE  leave
	CMPL R14, columns-80(SP)
	JGE  end
	CMPL R14, BP
	JLE  leave
	MOVL BP, (R9)
	MOVL R14, 4(R9)
	CMPL BP, -4(R8)
	JLT  within
	CMPL R14, (R8)
	JGE  replace

insert:
	// They come before the next change above.
	SPAN(R14, BP)
	INCQ R10
	ADDQ $8, R9
	JMP  step

more1:
	REST(BP, run1)

more2:
	REST(R14, run2)

end:
	// The second change is the end of the row, or both are.
	CMPL BP, columns-80(SP)
	JGE  rest
	MOVL columns-80(SP), R14
	MOVL BP, (R9)
	MOVL R14, 4(R9)
	CMPL BP, -4(R8)
	JLT  within

replace:
	// Changes above up to the first one here go in pairs.
	MOVL 4(R8), R14
	CMPL BP, R14
	JLE  first
	MOVL (R8), R15
	ADDQ $8, R8
	SPAN(R15, R14)
	INCQ R10
	MOVL 4(R9), R14
	CMPL R14, (R8)
	JLT  insert
	JMP  replace

first:
	MOVL (R8), R15
	ADDQ $4, R8
	CMPL R15, BP
	JEQ  second
	SPAN(R15, BP)
	INCQ R10

second:
	ADDQ $4, R9

secondPair:
	MOVL (R9), BP
	CMPL BP, columns-80(SP)
	JGE  rest
	MOVL (R8), R15
	MOVL 4(R8), R14
	CMPL BP, R14
	JLT  secondHere
	ADDQ $8, R8
	SPAN(R15, R14)
	INCQ R10
	JMP  secondPair

secondHere:
	ADDQ $4, R8
	CMPL R15, BP
	JEQ  secondDone
	SPAN(R15, BP)
	INCQ R10

secondDone:
	ADDQ $4, R9
	JMP  step

within:
	// The first change ends the last span early, and the change above that ended it is the
	// next again.
	MOVL -4(R8), R15
	ADDL R11, R15
	CMPL R15, (list_above-4)(DI)(R10*4)
	JNE  leave
	ADDL R11, BP
	MOVL BP, (list_above-4)(DI)(R10*4)
	SUBQ $4, R8
	JMP  second

behind:
	// So does this change.
	MOVL -4(R8), R15
	CMPL R14, -4(R9)
	JLE  leave
	ADDL R11, R15
	CMPL R15, (list_above-4)(DI)(R10*4)
	JNE  leave
	MOVL R14, (R9)
	ADDL R11, R14
	MOVL R14, (list_above-4)(DI)(R10*4)
	SUBQ $4, R8
	ADDQ $4, R9
	JMP  step

ahead:
	// The change moves past the next one above, or the row ends.
	CMPL R15, columns-80(SP)
	JGE  finish
	CMPL R14, columns-80(SP)
	JGE  rest
	MOVL R14, (R9)

aheadPair:
	MOVL (R8), R15
	MOVL 4(R8), R14
	ADDQ $8, R8
	SPAN(R15, R14)
	INCQ R10
	MOVL (R9), R14
	CMPL R14, 4(R8)
	JGE  aheadPair
	MOVL (R8), R15
	ADDQ $4, R8
	CMPL R15, R14
	JEQ  aheadDone
	SPAN(R15, R14)
	INCQ R10

aheadDone:
	ADDQ $4, R9
	JMP  step

finish:
	// The end of the row above is that of this one: keep the bits behind its code.
	MOVQ    refEnd-16(SP), BP
	SUBQ    R8, BP
	SARQ    $2, BP
	XORL    R14, R14
	ADDQ    R13, BP                    // codes for the changes that were left
	CMOVQLT R14, BP
	MOVBLZX tables_bits(DX)(AX*1), AX
	ADDL    AX, CX
	LEAL    1(BP), R14
	CMPQ    R13, BP
	CMOVLGT R14, AX
	SHLXQ   AX, R12, BX
	SUBL    AX, CX
	SUBQ    R13, BP
	LEAQ    (R9)(BP*4), R9
	JMP     close

rest:
	// No change is left here.
	MOVL (R8), R15
	CMPL R15, columns-80(SP)
	JGE  close
	MOVL 4(R8), R14
	ADDQ $8, R8
	SPAN(R15, R14)
	INCQ R10
	JMP  rest

close:
	VMOVDQU Y1, (R9)
	VMOVDQU Y1, 32(R9)
	VMOVDQU Y1, 64(R9)
	MOVQ    R9, refEnd-16(SP)
	MOVQ    row-32(SP), R8
	MOVQ    above-24(SP), R9
	MOVQ    R8, above-24(SP)
	MOVQ    R9, row-32(SP)

closed:
	CMPL align-112(SP), $0
	JNE  nextByte

ready:
	ADDL width-72(SP), R11
	DECQ left-64(SP)
	JEQ  out
	CMPQ R10, $const_spanLimit
	JGE  out
	CMPL R11, $(1<<30)
	JHI  out
	CMPQ R8, refEnd-16(SP)
	JNE  row

	// Below a blank row, one bit is another.
	TESTQ BX, BX
	JPL   row
	TESTL CX, CX
	JEQ   row
	ADDQ  BX, BX
	DECL  CX
	TAG
	JMP   closed

nextByte:
	MOVL  CX, AX
	ANDL  $7, AX
	SHLXQ AX, BX, BX
	SUBL  AX, CX
	JMP   ready

leave:
	// Go does this row.
	MOVQ src0-40(SP), SI
	MOVQ buf0-48(SP), BX
	MOVQ n0-56(SP), CX
	MOVQ spans0-104(SP), R10

out:
	MOVQ  d+0(FP), AX
	SUBQ  Decoder_src(AX), SI
	MOVQ  SI, Decoder_pos(AX)
	MOVQ  BX, Decoder_buf(AX)
	MOVQ  CX, Decoder_n(AX)
	MOVQ  R10, Decoder_spans(AX)
	MOVQ  left-64(SP), BX
	MOVQ  BX, Decoder_left(AX)
	MOVQ  above-24(SP), CX
	MOVQ  refEnd-16(SP), BX
	SUBQ  CX, BX
	SHRQ  $2, BX
	ADDQ  $const_lead, BX
	MOVQ  BX, Decoder_nref(AX)
	SUBQ  $(4*const_lead), CX
	CMPQ  CX, Decoder_ref(AX)
	SETNE swapped+8(FP)

none:
	VZEROUPPER
	RET

DATA pairs<>+0(SB)/8, $0x0d0c090805040100
DATA pairs<>+8(SB)/8, $0x8080808080808080
DATA pairs<>+16(SB)/8, $0x0d0c090805040100
DATA pairs<>+24(SB)/8, $0x8080808080808080
GLOBL pairs<>(SB), RODATA|NOPTR, $32

DATA lasts<>+0(SB)/8, $0x0f0f0f0f0f0f0f0f
DATA lasts<>+8(SB)/8, $0x0f0f0f0f0f0f0f0f
GLOBL lasts<>(SB), RODATA|NOPTR, $16

// KEEP lists the bytes at the positions in POS that differ from the one before, by the mask
// of those that do not, and the sums in X5 up to them.
#define KEEP(POS, MASK) \
	VPMOVZXBD (SI)(MASK*8), Y0 \
	VMOVQ     (SI)(MASK*8), X1 \
	VPERMD    POS, Y0, Y0 \
	VPSHUFB   X1, X5, X1 \
	VMOVDQU   Y0, list_pos(DI)(R10*4) \
	VMOVQ     X1, list_val(DI)(R10*1) \
	POPCNTL   MASK, MASK \
	SUBQ      MASK, R10 \
	ADDQ      $8, R10

// func spansAVX2(l *list, keep *[256][8]uint8, base, flip uint32, from, to, count int) (done, listed int)
//
// Each span adds to the byte with its first pixel and, if that is another, to the one with
// its last. The sums of these values from the start up to where the position changes are
// listed first. What a byte adds to them is its value.
//
//	AX, BX  number of the span and of the last ones that 8 can start at
//	R10     bytes listed
//	Y8, X7  position before, in all places or the last, and the sum so far, in all bytes
TEXT ·spansAVX2(SB), NOSPLIT, $192-64
	MOVQ         l+0(FP), DI
	MOVQ         keep+8(FP), SI
	MOVQ         from+24(FP), AX
	MOVQ         to+32(FP), BX
	SUBQ         $8, BX
	MOVQ         count+40(FP), R10
	VPCMPEQD     Y15, Y15, Y15
	VPSRLD       $29, Y15, Y14                   // 7
	VPSRLD       $24, Y15, Y13                   // 255
	VPSRLD       $25, Y15, Y12                   // 127
	VPSRLD       $31, Y15, Y11                   // 1
	MOVL         base+16(FP), CX
	VMOVD        CX, X10
	VPBROADCASTD X10, Y10
	MOVL         flip+20(FP), CX
	VMOVD        CX, X9
	VPBROADCASTD X9, Y9
	VPBROADCASTD (list_pos-4)(DI)(R10*4), Y8
	VPXOR        X7, X7, X7
	NEGB         (list_val-1)(DI)(R10*1)
	PCALIGN      $32

next:
	VMOVDQU    list_above(DI)(AX*4), Y0
	VMOVDQU    list_here(DI)(AX*4), Y1
	VMOVDQU    list_sides(DI)(AX*4), Y2
	VPSLLD     $29, Y2, Y2
	VPCMPGTD   Y0, Y1, Y3
	VPXOR      Y3, Y2, Y2
	VPXOR      Y9, Y2, Y2
	VPOR       Y11, Y2, Y2                      // below 0 if the pixels turn 0
	VPMINUD    Y0, Y1, Y3                       // first pixel
	VPMAXUD    Y0, Y1, Y4
	VPADDD     Y15, Y4, Y4                      // last pixel
	VPAND      Y14, Y3, Y5
	VPAND      Y14, Y4, Y6
	VPSRLVD    Y5, Y13, Y5                      // pixels of the byte from the first on
	VPSRLVD    Y6, Y12, Y6                      // and behind the last
	VPSRLD     $3, Y3, Y3
	VPSRLD     $3, Y4, Y4
	VPSUBD     Y3, Y4, Y0
	VPCMPGTD   Y11, Y0, Y1
	VPADDD     Y10, Y3, Y3
	VPADDD     Y10, Y4, Y4
	CMPQ       AX, BX
	JGT        single
	VPTEST     Y1, Y1
	JNE        single                           // there are bytes in between
	VPCMPEQD   Y3, Y4, Y1
	VPAND      Y1, Y6, Y0
	VPANDN     Y5, Y0, Y5
	VPXOR      Y13, Y6, Y6
	VPANDN     Y6, Y1, Y6
	VPSIGND    Y2, Y5, Y5                       // value of the first byte
	VPSIGND    Y2, Y6, Y6                       // and of the last, if it is another
	VPAND      Y13, Y5, Y5
	VPSLLD     $8, Y6, Y6
	VPOR       Y6, Y5, Y5
	VPSHUFB    pairs<>(SB), Y5, Y5
	VPERMQ     $8, Y5, Y5
	VPSLLDQ    $1, X5, X0
	VPADDB     X0, X5, X6
	VPSLLDQ    $2, X6, X0
	VPADDB     X0, X6, X6
	VPSLLDQ    $4, X6, X0
	VPADDB     X0, X6, X6
	VPSLLDQ    $8, X6, X0
	VPADDB     X0, X6, X6
	VPADDB     X7, X6, X6
	VPSUBB     X5, X6, X5
	VPSHUFB    lasts<>(SB), X6, X7
	VPUNPCKLDQ Y4, Y3, Y0
	VPUNPCKHDQ Y4, Y3, Y1
	VPERM2I128 $0x20, Y1, Y0, Y2
	VPERM2I128 $0x31, Y1, Y0, Y3
	VPERM2I128 $0x21, Y2, Y8, Y0
	VPALIGNR   $12, Y0, Y2, Y0
	VPERM2I128 $0x21, Y3, Y2, Y1
	VPALIGNR   $12, Y1, Y3, Y1
	VMOVDQA    Y3, Y8
	VPCMPEQD   Y0, Y2, Y0
	VPCMPEQD   Y1, Y3, Y1
	VMOVMSKPS  Y0, R8
	VMOVMSKPS  Y1, R9
	KEEP(Y2, R8)
	VPSRLDQ    $8, X5, X5
	KEEP(Y3, R9)
	ADDQ       $8, AX

checked:
	CMPQ R10, $(const_partLimit-16)
	JGT  done
	CMPQ AX, to+32(FP)
	JLT  next

done:
	MOVQ    AX, done+48(FP)
	MOVQ    R10, listed+56(FP)
	VPEXTRB $0, X7, list_val(DI)(R10*1)
	MOVQ    count+40(FP), AX

	// Take the difference between one sum and the next.
value:
	VMOVDQU list_val(DI)(AX*1), Y0
	VPSUBB  (list_val-1)(DI)(AX*1), Y0, Y0
	VMOVDQU Y0, (list_val-1)(DI)(AX*1)
	ADDQ    $32, AX
	CMPQ    AX, R10
	JLE     value
	VZEROUPPER
	RET

single:
	// Go on with up to 8 spans one by one.
	VPXOR        Y13, Y6, Y6                    // pixels of the byte up to the last
	VPAND        Y5, Y6, Y0
	VPSIGND      Y2, Y0, Y0
	VPSIGND      Y2, Y5, Y5
	VPSIGND      Y2, Y6, Y6
	VMOVDQU      Y3, first-32(SP)
	VMOVDQU      Y4, last-64(SP)
	VMOVDQU      Y0, both-96(SP)                // value if both are in one byte
	VMOVDQU      Y5, firstValue-128(SP)
	VMOVDQU      Y6, lastValue-160(SP)
	VMOVDQU      Y2, sign-192(SP)
	VEXTRACTI128 $1, Y8, X8
	VPEXTRD      $3, X8, R8
	VPEXTRB      $0, X7, R9
	XORL         CX, CX

span:
	MOVL first-32(SP)(CX*4), R11
	MOVL last-64(SP)(CX*4), R12
	MOVL R11, list_pos(DI)(R10*4)
	MOVB R9, list_val(DI)(R10*1)
	CMPL R8, R11
	ADCQ $0, R10
	MOVL R12, R8
	SUBL R11, R12
	JNE  between
	ADDL both-96(SP)(CX*4), R9

spanned:
	INCQ AX
	CMPQ R10, $(const_partLimit-16)
	JGT  singleDone
	CMPQ AX, to+32(FP)
	JGE  singleDone
	INCQ CX
	CMPQ CX, $8
	JNE  span

singleDone:
	VMOVD        R8, X8
	VPBROADCASTD X8, Y8
	VMOVD        R9, X7
	VPBROADCASTB X7, X7
	JMP          checked

between:
	ADDL firstValue-128(SP)(CX*4), R9
	XORL R13, R13                               // 255 with the sign, modulo 256
	CMPL sign-192(SP)(CX*4), $0
	SETLT R13
	LEAL -1(R13)(R13*1), R13

byte:
	INCL R11
	MOVL R11, list_pos(DI)(R10*4)
	MOVB R9, list_val(DI)(R10*1)
	INCQ R10
	ADDL R13, R9
	DECL R12
	JNE  byte
	SUBL R13, R9
	ADDL lastValue-160(SP)(CX*4), R9
	JMP  spanned
