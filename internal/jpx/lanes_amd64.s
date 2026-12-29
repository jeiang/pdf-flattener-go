//go:build !purego

#include "go_asm.h"
#include "textflag.h"

// The kernels decode a symbol in each of 16 lanes per step. A vector has an element of 32
// bits for each lane. Registers between steps:
//
//	R12        lanes
//	R13        the laneSpill that will be written next
//	R15        lanes that ended a unit in the last step
//	Z0, Z1     A and C, with the 16 bits the standard compares on top
//	Z2, Z3     the bits that follow in the data, and a set one after the last of them
//	Z4 to Z7   states of the contexts: each of a lane's 16 bytes is one
//	Z8         where the state for the next symbol is, in each byte
//	Z9, Z10    window with the significant coefficients, upper and lower half
//	Z11, Z12   window with the negative ones
//	Z13        coefficients of the unit that are still to be coded, without the current one
//	Z14        those that were not significant when the unit began
//	Z15        the shift that moves the neighbors of the current one to the top of a window
//	Z16        these neighbors, the way Z25 has them for the next one
//	Z17, Z18   bit of the current one in a window
//	Z19, Z20   bit of the one before, whose sign may be what is being decoded
//	Z21        neighbors of the current one that come later
//	Z22        laneBlock.kinds
//	K5         lanes where the sign to be decoded is not flipped
//	K6         lanes where Z15 is 32 or more
//	K7         lanes that decode a sign

#define NEG (laneBlock_neg-laneBlock_sig)

// BEGIN sets the registers for lanes without work.
#define BEGIN \
	MOVQ       l+0(FP), R12           \
	LEAQ       lanes_spill(R12), R13  \
	VMOVDQA64  lanes_half(R12), Z0    \
	VPXORQ     Z1, Z1, Z1             \
	VPTERNLOGD $0xff, Z2, Z2, Z2      \
	VMOVDQA64  Z2, Z3                 \
	VMOVDQA64  lanes_still(R12), Z4   \
	VMOVDQA64  Z4, Z5                 \
	VMOVDQA64  Z4, Z6                 \
	VMOVDQA64  Z4, Z7                 \
	VMOVDQA64  lanes_idle(R12), Z8    \
	VPXORQ     Z9, Z9, Z9             \
	VPXORQ     Z10, Z10, Z10          \
	VPXORQ     Z11, Z11, Z11          \
	VPXORQ     Z12, Z12, Z12          \
	VPXORQ     Z13, Z13, Z13          \
	VPXORQ     Z14, Z14, Z14          \
	VPXORQ     Z15, Z15, Z15          \
	VPXORQ     Z16, Z16, Z16          \
	VPXORQ     Z17, Z17, Z17          \
	VPXORQ     Z18, Z18, Z18          \
	VPXORQ     Z19, Z19, Z19          \
	VPXORQ     Z20, Z20, Z20          \
	VPXORQ     Z21, Z21, Z21          \
	VPXORQ     Z22, Z22, Z22          \
	KXORW      K5, K5, K5             \
	KXORW      K6, K6, K6             \
	KXORW      K7, K7, K7             \
	MOVL       $0xffff, R15

// LOOKUP puts the states for the next symbols into S.
#define LOOKUP(S, SPARE) \
	VMOVDQA64 Z8, S           \
	VPERMI2B  Z5, Z4, S       \
	VMOVDQA64 Z8, SPARE       \
	VPERMI2B  Z7, Z6, SPARE   \
	VPMOVB2M  Z8, K1          \
	VMOVDQU8  SPARE, K1, S

// DECODE decodes a symbol in each lane from its state in S and puts the next state into
// NEXT. The symbols are in K1.
#define DECODE(S, NEXT, SPARE) \
	KMOVD      lanes_odd(R12), K2               \
	VMOVDQA64  (lanes_qe+0)(R12), NEXT          \
	VPERMT2W.Z (lanes_qe+64)(R12), S, K2, NEXT  \ // Qe
	VPCMPUD    $5, NEXT, Z1, K2                 \ // C is not below it
	VPSUBD     NEXT, Z0, Z0                     \
	VPCMPUD    $1, NEXT, Z0, K3                 \ // but what is left of A is
	VPSUBD     NEXT, Z1, K2, Z1                 \
	KXNORW     K2, K3, K3                       \ // the less probable symbol
	VPBLENDMD  Z0, NEXT, K2, Z0                 \
	VPLZCNTD   Z0, SPARE                        \
	VPMOVD2M   Z0, K2                           \ // the state stays as it is
	VPSLLVD    SPARE, Z0, Z0                    \
	VPSHLDVD   SPARE, Z2, Z1                    \
	VPSHLDVD   SPARE, Z3, Z2                    \
	VPSLLVD    SPARE, Z3, Z3                    \
	VMOVDQA64  (lanes_next+0)(R12), NEXT        \
	VPERMT2B   (lanes_next+64)(R12), S, NEXT    \
	VMOVDQA64  (lanes_next+128)(R12), SPARE     \
	VPERMT2B   (lanes_next+192)(R12), S, SPARE  \
	VMOVDQA32  SPARE, K3, NEXT                  \
	VPTESTMD   lanes_flip(R12), S, K1           \
	KXORW      K3, K1, K1                       \
	VMOVDQA32  S, K2, NEXT

// KEEP writes the states back.
#define KEEP(NEXT) \
	VPCMPEQB (lanes_slot+0)(R12), Z8, K2   \
	VMOVDQU8 NEXT, K2, Z4                  \
	VPCMPEQB (lanes_slot+64)(R12), Z8, K2  \
	VMOVDQU8 NEXT, K2, Z5                  \
	VPCMPEQB (lanes_slot+128)(R12), Z8, K2 \
	VMOVDQU8 NEXT, K2, Z6                  \
	VPCMPEQB (lanes_slot+192)(R12), Z8, K2 \
	VMOVDQU8 NEXT, K2, Z7

// SEARCH finds the coefficient that comes after the current one unless its sign does: its
// number goes to Z23, its shift to Z24 and K4, and its neighbors to the top of Z25. K2 has
// the lanes with one.
#define SEARCH \
	VPLZCNTD  Z13, Z23                     \
	VPTESTMD  Z13, Z13, K2                 \
	VPCMPUD   $5, lanes_far(R12), Z23, K4  \
	VPERMB    lanes_shift(R12), Z23, Z24   \
	VPBLENDMD Z10, Z9, K4, Z25             \
	VPSHLDVD  Z24, Z10, Z25

// AROUND makes Z25 what the tables of contexts take: two bytes with all neighbors and two
// with those that count for a sign.
#define AROUND \
	VMOVDQA64      lanes_turnW(R12), Z28                \
	VPMULTISHIFTQB Z25, Z28, Z25                        \
	VPTERNLOGD.Z   $0xec, lanes_maskW(R12), Z22, K2, Z25 // Z25 & mask | Z22

// TURN makes the numbers of contexts from Z25 and, for the sign of the current coefficient,
// from Z16 and the negative ones around it: Z27 has where the states are, in the first byte
// for significance and in the third for the sign, and K5 is set for the next step.
#define TURN \
	VPBLENDMD      Z12, Z11, K6, Z26                    \
	VPSHLDVD       Z15, Z12, Z26                        \
	VMOVDQA64      lanes_turnG(R12), Z28                \
	VPMULTISHIFTQB Z26, Z28, Z26                        \
	VPTERNLOGD     $0xec, lanes_maskG(R12), Z16, Z26    \ // Z26 & mask | Z16
	VMOVDQA64      (lanes_near+0)(R12), Z27             \
	VPERMT2B       (lanes_near+64)(R12), Z25, Z27       \
	VMOVDQA64      (lanes_cross+0)(R12), Z28            \
	VPERMT2B       (lanes_cross+64)(R12), Z26, Z28      \
	VPTERNLOGD     $0xd8, lanes_upper(R12), Z28, Z27    \ // the upper half of Z28 and the lower one of Z27
	VPMADDUBSW     lanes_ones(R12), Z27, Z27            \
	VPTESTMD       lanes_upright(R12), Z27, K5          \
	VMOVDQA64      (lanes_context+0)(R12), Z28          \
	VPERMI2B       (lanes_context+64)(R12), Z28, Z27    \
	VPORD          lanes_lane(R12), Z27, Z27

// GO makes the next coefficient the current one.
#define GO \
	VMOVDQA64 Z17, Z19                    \
	VMOVDQA64 Z18, Z20                    \
	VMOVDQA64 (lanes_high+0)(R12), Z17    \
	VPERMT2D  (lanes_high+64)(R12), Z23, Z17 \
	VMOVDQA64 (lanes_low+0)(R12), Z18     \
	VPERMT2D  (lanes_low+64)(R12), Z23, Z18 \
	VMOVDQA64 Z24, Z15                    \
	VMOVDQA64 Z25, Z16                    \
	KMOVW     K4, K6

// SPILL lets the scalar code read the windows and the data. It does so in the next step,
// when R13 is where these have been written in this one.
#define SPILL \
	VMOVDQA64 Z9, laneSpill_whi(R13)   \
	VMOVDQA64 Z10, laneSpill_wlo(R13)  \
	VMOVDQA64 Z11, laneSpill_ghi(R13)  \
	VMOVDQA64 Z12, laneSpill_glo(R13)  \
	VMOVDQA64 Z2, laneSpill_dhi(R13)   \
	VMOVDQA64 Z3, laneSpill_dlo(R13)   \
	XORQ      lanes_toggle(R12), R13

// LEAVE writes the windows of lane BX back and shows their first and last rows to the
// stripes above and below. SI has the significant coefficients after that, and R8 those
// that the stripe below sees.
#define LEAVE \
	MOVQ lanes_at(R12)(BX*8), R9       \
	MOVL laneSpill_whi(R13)(BX*4), SI  \
	MOVL laneSpill_wlo(R13)(BX*4), AX  \
	SHLQ $32, SI                       \
	ORQ  AX, SI                        \
	MOVL laneSpill_ghi(R13)(BX*4), DI  \
	MOVL laneSpill_glo(R13)(BX*4), AX  \
	SHLQ $32, DI                       \
	ORQ  AX, DI                        \
	MOVQ SI, (R9)                      \
	MOVQ DI, NEG(R9)                   \
	MOVQ SI, AX                        \
	ANDQ lanes_row0(R12), AX           \
	SHRQ $4, AX                        \
	ORQ  AX, -64(R9)                   \
	MOVQ SI, R8                        \
	ANDQ lanes_row3(R12), R8           \
	SHLQ $4, R8                        \
	ORQ  R8, 64(R9)                    \
	MOVQ DI, AX                        \
	ANDQ lanes_row0(R12), AX           \
	SHRQ $4, AX                        \
	ORQ  AX, (NEG-64)(R9)              \
	ANDQ lanes_row3(R12), DI           \
	SHLQ $4, DI                        \
	ORQ  DI, (NEG+64)(R9)

// NEWS finds the units of lane BX with significant neighbors in the one that LEAVE wrote
// back: to the right of it, and below. They are in CX, or in AX if they are in the next 8
// stripes.
#define NEWS \
	MOVQ  lanes_unit(R12)(BX*8), R10 \
	ANDL  $0x7800, SI   \
	ADDL  $0x7800, SI   \
	SHRL  $14, SI       \
	ANDL  $2, SI        \
	RORXQ $50, R8, AX   \
	RORXQ $6, R8, CX    \
	ORL   CX, AX        \
	ANDL  $0x280, AX    \
	ORL   SI, AX        \
	XORL  CX, CX        \
	TESTQ R8, R8        \
	SETNE CH            \
	ORL   CX, AX        \
	SHLXQ R10, AX, CX   \
	NOTQ  R10           \
	SHRQ  $1, AX        \
	SHRXQ R10, AX, AX

// WHERE updates lanes.base for lane BX, whose registers with data are at HI and LO.
#define WHERE(HI, LO) \
	MOVL   HI, AX                    \
	MOVL   LO, CX                    \
	SHLQ   $32, AX                   \
	ORQ    CX, AX                    \
	TZCNTQ AX, AX                    \
	SUBL   $7, AX                    \
	ADDL   AX, lanes_base(R12)(BX*4)

// BITS reads the data from lanes.base on into AX.
#define BITS \
	MOVL    lanes_base(R12)(BX*4), CX \
	CMPL    CX, lanes_end(R12)(BX*4)  \
	CMOVLHI lanes_end(R12)(BX*4), CX  \
	MOVL    CX, lanes_base(R12)(BX*4) \
	MOVL    CX, AX                    \
	SHRL    $3, AX                    \
	ADDQ    lanes_data(R12)(BX*8), AX \
	MOVBEQ  (AX), AX                  \
	ANDL    $7, CX                    \
	SHLXQ   CX, AX, AX                \
	ANDQ    $-256, AX                 \
	ORQ     $0x80, AX

// WINDOW loads the window at AT into W. Its upper two bytes may have been written just now,
// with those behind them.
#define WINDOW(AT, W) \
	MOVQ    (AT-2)(R9), W  \
	MOVWLZX (AT+6)(R9), AX \
	SHRQ    $16, W         \
	SHLQ    $48, AX        \
	ORQ     AX, W

// UNIT turns to unit R10, the first one in CX. R11 is where the lane is in its block, SI
// has the significant coefficients in the window and DI the negative ones.
#define UNIT \
	BLSRQ   CX, CX                       \
	MOVQ    CX, lanes_units(R12)(BX*8)   \
	MOVQ    R10, lanes_unit(R12)(BX*8)   \
	MOVQ    lanes_masks(R12)(BX*8), R11  \
	MOVWLZX lanes_offset(R12)(R10*2), R9 \
	ADDQ    R11, R9                      \
	MOVQ    R9, lanes_at(R12)(BX*8)      \
	WINDOW(0, SI)                        \
	WINDOW(NEG, DI)

// ENTER puts the unit into the registers: the windows, AX for Z13, and R8 for Z14. K1 is
// left with the lane's bit.
#define ENTER \
	MOVQ         SI, (lanes_temp+0)(R12)       \
	MOVQ         DI, (lanes_temp+8)(R12)       \
	MOVL         AX, (lanes_temp+16)(R12)      \
	MOVL         R8, (lanes_temp+20)(R12)      \
	BITS                                       \
	MOVQ         AX, (lanes_temp+24)(R12)      \
	KMOVW        lanes_bit(R12)(BX*2), K1      \
	VPBROADCASTD (lanes_temp+4)(R12), K1, Z9   \
	VPBROADCASTD (lanes_temp+0)(R12), K1, Z10  \
	VPBROADCASTD (lanes_temp+12)(R12), K1, Z11 \
	VPBROADCASTD (lanes_temp+8)(R12), K1, Z12  \
	VPBROADCASTD (lanes_temp+16)(R12), K1, Z13 \
	VPBROADCASTD (lanes_temp+20)(R12), K1, Z14 \
	VPBROADCASTD (lanes_temp+28)(R12), K1, Z2  \
	VPBROADCASTD (lanes_temp+24)(R12), K1, Z3

// STORE puts the states and the position of lane BX back into its block, R11.
#define STORE \
	VMOVDQA64 Z4, (lanes_regs+128)(R12)        \
	VMOVDQA64 Z5, (lanes_regs+192)(R12)        \
	VMOVDQA64 Z6, (lanes_regs+256)(R12)        \
	VMOVDQA64 Z7, (lanes_regs+320)(R12)        \
	MOVQ      lanes_block(R12)(BX*8), R11      \
	MOVL      lanes_base(R12)(BX*4), AX        \
	MOVL      AX, laneBlock_pos(R11)           \
	MOVL      (lanes_regs+128)(R12)(BX*4), AX  \
	MOVL      AX, (laneBlock_states+0)(R11)    \
	MOVL      (lanes_regs+192)(R12)(BX*4), AX  \
	MOVL      AX, (laneBlock_states+4)(R11)    \
	MOVL      (lanes_regs+256)(R12)(BX*4), AX  \
	MOVL      AX, (laneBlock_states+8)(R11)    \
	MOVL      (lanes_regs+320)(R12)(BX*4), AX  \
	MOVL      AX, (laneBlock_states+12)(R11)

// SOURCE makes the data of block R11 that of lane BX.
#define SOURCE \
	MOVQ laneBlock_data(R11), AX    \
	MOVQ AX, lanes_data(R12)(BX*8)  \
	MOVL laneBlock_pos(R11), AX     \
	MOVL AX, lanes_base(R12)(BX*4)  \
	MOVL laneBlock_end(R11), AX     \
	MOVL AX, lanes_end(R12)(BX*4)

// FETCH takes the next block for lane BX, R11, or goes to NOTHING. A and C are left to the
// caller. CX has the units to begin with, and K1 the lane's bit.
#define FETCH(NOTHING) \
	MOVQ         lanes_jobs(R12), AX                \
	CMPQ         AX, lanes_jobsEnd(R12)             \
	JEQ          NOTHING                            \
	MOVQ         (AX), R11                          \
	ADDQ         $8, AX                             \
	MOVQ         AX, lanes_jobs(R12)                \
	MOVQ         R11, lanes_block(R12)(BX*8)        \
	MOVQ         R11, lanes_masks(R12)(BX*8)        \
	KMOVW        lanes_bit(R12)(BX*2), K1           \
	VPBROADCASTD (laneBlock_states+0)(R11), K1, Z4  \
	VPBROADCASTD (laneBlock_states+4)(R11), K1, Z5  \
	VPBROADCASTD (laneBlock_states+8)(R11), K1, Z6  \
	VPBROADCASTD (laneBlock_states+12)(R11), K1, Z7 \
	VPBROADCASTD laneBlock_kinds(R11), K1, Z22      \
	SOURCE                                          \
	MOVQ         (laneBlock_open+0)(R11), AX        \
	MOVQ         AX, (lanes_open+0)(R12)(BX*8)      \
	MOVQ         (laneBlock_open+8)(R11), AX        \
	MOVQ         AX, (lanes_open+128)(R12)(BX*8)    \
	MOVQ         (laneBlock_todo+8)(R11), AX        \
	MOVQ         AX, lanes_later8(R12)(BX*8)        \
	MOVQ         (laneBlock_todo+0)(R11), CX

// STOP ends the work of lane BX. The flags tell whether there are others.
#define STOP \
	LEAQ  lanes_spare(R12), AX       \
	MOVQ  AX, lanes_data(R12)(BX*8)  \
	MOVL  $0, lanes_base(R12)(BX*4)  \
	MOVL  $0, lanes_end(R12)(BX*4)   \
	MOVL  lanes_busy(R12), AX        \
	BTRL  BX, AX                     \
	MOVL  AX, lanes_busy(R12)        \
	TESTL AX, AX

// REFILL reads new data in all lanes, as some lane has too few bits left for a symbol. The
// scalar code is going to look for those of lanes that wait for it where the last step left
// them.
#define REFILL(LOOP) \
	MOVQ      R13, R9                      \
	XORQ      lanes_toggle(R12), R9        \
	VMOVDQA64 Z2, laneSpill_dhi(R13)       \
	VMOVDQA64 Z3, laneSpill_dlo(R13)       \
	MOVL      $15, BX                      \
LOOP:                                      \
	WHERE(laneSpill_dhi(R13)(BX*4), laneSpill_dlo(R13)(BX*4)) \
	BITS                                   \
	MOVL      AX, laneSpill_dlo(R9)(BX*4)  \
	SHRQ      $32, AX                      \
	MOVL      AX, laneSpill_dhi(R9)(BX*4)  \
	SUBL      $1, BX                       \
	JCC       LOOP                         \
	VMOVDQA64 laneSpill_dhi(R9), Z2        \
	VMOVDQA64 laneSpill_dlo(R9), Z3

// UNIFORM decodes a symbol in the context whose state never changes. SI is A, DI has C on
// top of the bits after it, and R9 the interval of the less probable symbol, a one, in the
// same place. The symbol is added to R10 as its last bit, and the bits taken are to R11.
#define UNIFORM \
	LEAL    -0x56010000(SI), AX \
	MOVL    $0x56010000, SI     \
	MOVQ    DI, CX              \
	SUBQ    R9, CX              \
	CMOVQCC CX, DI              \
	SBBL    R8, R8              \ // C was below it
	CMPL    AX, SI              \
	SBBL    CX, CX              \ // but what is left of A is, too
	XORL    R8, CX              \
	ANDL    $1, CX              \
	LEAL    (CX)(R10*2), R10    \
	TESTL   R8, R8              \
	CMOVLEQ AX, SI              \
	LZCNTL  SI, CX              \
	SHLXL   CX, SI, SI          \
	SHLXQ   CX, DI, DI          \
	ADDL    CX, R11

// func significance16(l *lanes, blocks **laneBlock)
TEXT ·significance16(SB), NOSPLIT, $0-16
	BEGIN

step:
	LOOKUP(Z25, Z26)
	DECODE(Z25, Z26, Z27)
	KEEP(Z26)

	// What was decoded is a sign or tells whether a coefficient is significant.
	KXNORW K1, K5, K3
	KANDW  K7, K3, K3 // negative ones
	KANDNW K1, K7, K1 // significant ones, whose sign is next
	KMOVW  K1, K7

	VPTESTNMD lanes_spent(R12), Z2, K2
	KORTESTW  K2, K2
	JNE       trap

filled:
	SEARCH
	AROUND
	TURN
	VPORD      Z19, Z11, K3, Z11
	VPORD      Z20, Z12, K3, Z12
	VPORD      Z17, Z9, K1, Z9
	VPORD      Z18, Z10, K1, Z10
	VPTERNLOGD $0xf8, Z14, Z21, K1, Z13 // neighbors that are scanned later
	VMOVDQA64  (lanes_later+0)(R12), Z21
	VPERMT2D   (lanes_later+64)(R12), Z23, Z21
	GO
	VMOVDQA64  lanes_first(R12), Z28
	VPSRLVD    Z23, Z28, Z28
	KNOTW      K1, K4
	VPXORD     Z28, Z13, K4, Z13 // the others go on to the next one
	VMOVDQA64  lanes_copy0(R12), Z28
	VPBLENDMD  lanes_copy2(R12), Z28, K1, Z28
	VPSHUFB    Z28, Z27, Z8
	KORW       K1, K2, K2
	KMOVW      K2, AX
	SPILL
	ANDNL      lanes_busy(R12), AX, AX
	MOVL       R15, DX
	ANDNL      AX, DX, R15 // lanes that ended their unit
	TESTL      DX, DX
	JEQ        step

service:
	TZCNTL DX, BX
	BLSRL  DX, DX
	LEAVE
	WHERE(laneSpill_dhi(R13)(BX*4), laneSpill_dlo(R13)(BX*4))

	NEWS
	ORQ    lanes_units(R12)(BX*8), CX
	ANDQ   (lanes_open+0)(R12)(BX*8), CX
	ORQ    AX, lanes_later8(R12)(BX*8)
	TZCNTQ CX, R10
	JCS    half

unit:
	UNIT
	LEAQ  (SI)(SI*1), AX
	ORQ   SI, AX
	RORXQ $1, SI, CX
	ORQ   CX, AX
	RORXQ $6, AX, CX
	RORXQ $58, AX, R8
	ORQ   CX, AX
	ORQ   R8, AX
	PEXTQ lanes_inner(R12), AX, AX
	MOVL  (laneBlock_units+laneUnit_free)(R11)(R10*8), R8
	ANDL  R8, AX // not significant but next to one that is
	ENTER

next:
	TESTL DX, DX
	JNE   service
	JMP   step

half:
	MOVQ   lanes_later8(R12)(BX*8), CX
	MOVQ   (lanes_open+128)(R12)(BX*8), AX
	ANDQ   AX, CX
	JEQ    end
	MOVQ   AX, (lanes_open+0)(R12)(BX*8)
	MOVQ   $0, (lanes_open+128)(R12)(BX*8)
	ADDQ   $512, lanes_masks(R12)(BX*8)
	TZCNTQ CX, R10
	JMP    unit

end:
	VMOVDQA64    Z0, (lanes_regs+0)(R12)
	VMOVDQA64    Z1, (lanes_regs+64)(R12)
	STORE
	MOVL         (lanes_regs+0)(R12)(BX*4), AX
	MOVL         AX, laneBlock_a(R11)
	MOVL         (lanes_regs+64)(R12)(BX*4), AX
	MOVL         AX, laneBlock_c(R11)
	FETCH(over)
	VPBROADCASTD laneBlock_a(R11), K1, Z0
	VPBROADCASTD laneBlock_c(R11), K1, Z1
	TZCNTQ       CX, R10
	JCC          unit
	JMP          half

over:
	STOP
	JNE next
	VZEROUPPER
	RET

trap:
	REFILL(refill)
	JMP filled

// func cleanup16(l *lanes, blocks **laneBlock)
//
// Here Z14 has the first row of the columns that may be coded as a run, Z21 is the number of
// the current coefficient, and lanes.runs tells for which lanes it stands for a whole column.
TEXT ·cleanup16(SB), NOSPLIT, $8-16
	BEGIN
	MOVL $0, lanes_runs(R12)

step:
	LOOKUP(Z25, Z26)
	DECODE(Z25, Z26, Z27)
	KEEP(Z26)
	KXNORW K1, K5, K3
	KANDW  K7, K3, K3 // negative ones
	KANDNW K1, K7, K1 // significant ones, whose sign is next, and columns with one

	VPTESTNMD lanes_scant(R12), Z2, K2
	KORTESTW  K2, K2
	JNE       trap

filled:
	SEARCH
	VMOVDQA64 lanes_first(R12), Z31
	VPSRLVD   Z23, Z31, Z31
	VPTESTMD  Z14, Z31, K7
	VPTESTNMD lanes_blank(R12), Z25, K7, K7 // columns coded as a run
	VMOVDQA64 lanes_column(R12), Z30
	VPSRLVD   Z23, Z30, K7, Z31
	AROUND
	VPORD     lanes_run(R12), Z25, K7, Z25
	TURN
	VPORD     Z19, Z11, K3, Z11
	VPORD     Z20, Z12, K3, Z12
	VPORD     Z17, Z9, K1, Z9
	VPORD     Z18, Z10, K1, Z10
	VMOVDQA64 Z0, laneSpill_a(R13)
	VMOVDQA64 Z1, laneSpill_c(R13)
	VMOVDQA64 Z7, laneSpill_last(R13)
	VMOVDQA64 Z21, laneSpill_at(R13)
	SPILL
	VMOVDQA64 Z23, Z21
	GO
	KNOTW     K1, K4
	VPXORD    Z31, Z13, K4, Z13 // the others go on to the next one
	VMOVDQA64 lanes_copy0(R12), Z28
	VPBLENDMD lanes_copy2(R12), Z28, K1, Z28
	VPSHUFB   Z28, Z27, Z8
	KORW      K1, K2, K2
	KMOVW     K2, AX
	KMOVW     K1, CX
	ANDL      lanes_runs(R12), CX
	KMOVD     K7, lanes_runs(R12)
	KMOVW     K1, K7
	ANDNL     lanes_busy(R12), AX, AX
	MOVL      R15, DX
	ANDNL     AX, R15, AX
	SHRL      $16, R15
	ANDNL     AX, R15, R15 // lanes that ended their unit
	SHLL      $16, CX
	ORL       CX, R15      // and those with a column that is not empty
	TESTL     DX, DX
	JEQ       step

service:
	TZCNTL  DX, BX
	BLSRL   DX, DX
	CMPL    BX, $16
	JCC     hit
	LEAVE
	WHERE(laneSpill_dhi(R13)(BX*4), laneSpill_dlo(R13)(BX*4))
	NEWS
	ANDNQ   (lanes_open+0)(R12)(BX*8), CX, SI
	ANDNQ   (lanes_open+128)(R12)(BX*8), AX, AX
	MOVQ    SI, (lanes_open+0)(R12)(BX*8)
	MOVQ    AX, (lanes_open+128)(R12)(BX*8)
	MOVBLZX (laneSpill_last+2)(R13)(BX*4), AX
	MOVL    AX, lanes_state(R12)(BX*4)
	MOVL    laneSpill_a(R13)(BX*4), R14
	MOVL    laneSpill_c(R13)(BX*4), BP
	MOVQ    lanes_units(R12)(BX*8), CX

pick:
	// Of the units in CX, those in SI are blank: all their columns are coded as runs. In what
	// comes before the first other unit, skip the columns that do not change the state. R14 and
	// BP are A and C.
	ANDNQ   CX, SI, DI // the other units
	BLSMSKQ DI, AX
	ANDQ    CX, SI
	ANDQ    AX, SI // blank ones before the first of them
	POPCNTQ SI, R11
	SHLL    $3, R11 // columns
	LEAL    -0x80000000(R14), AX
	CMPL    BP, AX
	CMOVLCS BP, AX
	SHRL    $16, AX
	MOVL    lanes_state(R12)(BX*4), R10
	IMULQ   lanes_share(R12)(R10*8), AX
	SHRQ    $32, AX
	CMPL    AX, R11
	CMOVLHI R11, AX
	MOVWLZX lanes_qe(R12)(R10*2), R10
	SHLL    $16, R10
	IMULL   AX, R10
	SUBL    R10, R14
	SUBL    R10, BP
	LEAL    (AX*4), R8 // coefficients to skip in the unit are the last 5 bits of it
	SHRL    $3, AX
	MOVL    $1, R10
	SHLXQ   AX, R10, R10
	PDEPQ   SI, R10, R10
	BLSIQ   DI, DI
	TESTQ   R10, R10
	CMOVQEQ DI, R10
	BLSMSKQ R10, DI
	ANDNQ   CX, DI, CX
	TZCNTQ  R10, R10
	JCS     half
	MOVQ    CX, lanes_units(R12)(BX*8)
	MOVQ    R10, lanes_unit(R12)(BX*8)
	MOVQ    lanes_masks(R12)(BX*8), R11
	MOVWLZX lanes_offset(R12)(R10*2), R9
	ADDQ    R11, R9
	MOVQ    R9, lanes_at(R12)(BX*8)
	WINDOW(0, SI)
	WINDOW(NEG, DI)
	MOVL    R14, (lanes_temp+32)(R12)
	MOVL    BP, (lanes_temp+36)(R12)
	MOVL    $-1, AX
	SHRXL   R8, AX, AX
	MOVL    (laneBlock_units+laneUnit_todo)(R11)(R10*8), R9
	LEAL    (R9)(R9*1), R8
	ANDL    R9, R8
	LEAL    (R8*4), CX
	ANDL    CX, R8
	ANDL    $0x88888888, R8 // columns with all four coefficients
	ANDL    R9, AX
	ENTER
	VPBROADCASTD (lanes_temp+32)(R12), K1, Z0
	VPBROADCASTD (lanes_temp+36)(R12), K1, Z1

next:
	TESTL DX, DX
	JNE   service
	JMP   step

half:
	MOVQ  lanes_later8(R12)(BX*8), CX
	TESTQ CX, CX
	JEQ   end
	MOVQ  (lanes_open+128)(R12)(BX*8), SI
	MOVQ  SI, (lanes_open+0)(R12)(BX*8)
	MOVQ  $0, lanes_later8(R12)(BX*8)
	ADDQ  $512, lanes_masks(R12)(BX*8)
	JMP   pick

end:
	STORE
	MOVL    R14, laneBlock_a(R11)
	MOVL    BP, laneBlock_c(R11)
	FETCH(over)
	MOVL    laneBlock_a(R11), R14
	MOVL    laneBlock_c(R11), BP
	MOVBLZX (laneBlock_states+14)(R11), AX
	MOVL    AX, lanes_state(R12)(BX*4)
	MOVQ    (lanes_open+0)(R12)(BX*8), SI
	JMP     pick

over:
	STOP
	JNE next
	VZEROUPPER
	RET

hit:
	// Two symbols tell which coefficient of the column is the first significant one.
	SUBL    $16, BX
	MOVL    laneSpill_a(R13)(BX*4), SI
	MOVL    laneSpill_c(R13)(BX*4), DI
	MOVL    laneSpill_dhi(R13)(BX*4), AX
	SHLQ    $32, DI
	ORQ     AX, DI
	MOVQ    $0x5601000000000000, R9
	XORL    R10, R10
	XORL    R11, R11
	UNIFORM
	UNIFORM
	SHRQ    $32, DI
	MOVL    SI, (lanes_temp+32)(R12)
	MOVL    DI, (lanes_temp+36)(R12)
	MOVL    laneSpill_dhi(R13)(BX*4), AX
	MOVL    laneSpill_dlo(R13)(BX*4), CX
	SHLQ    $32, AX
	ORQ     CX, AX
	SHLXQ   R11, AX, AX
	MOVQ    AX, (lanes_temp+24)(R12)

	// The window has the first one of the column now.
	MOVL    laneSpill_at(R13)(BX*4), AX
	LEAL    (AX)(R10*1), DI
	LEAL    (AX)(AX*2), CX
	SHRL    $1, CX
	MOVQ    $0x0100000000000000, R9
	SHRXQ   CX, R9, R9
	MOVL    laneSpill_whi(R13)(BX*4), SI
	MOVL    laneSpill_wlo(R13)(BX*4), AX
	SHLQ    $32, SI
	ORQ     AX, SI
	XORQ    R9, SI
	SHRXQ   R10, R9, R9
	ORQ     R9, SI
	MOVQ    SI, (lanes_temp+0)(R12)
	MOVQ    R9, (lanes_temp+8)(R12)
	MOVQ    lanes_masks(R12)(BX*8), R11
	MOVQ    lanes_unit(R12)(BX*8), R10
	MOVL    $0x7fffffff, AX
	SHRXL   DI, AX, AX
	ANDL    (laneBlock_units+laneUnit_todo)(R11)(R10*8), AX
	MOVL    AX, (lanes_temp+16)(R12)
	KMOVW   lanes_bit(R12)(BX*2), K1
	VPBROADCASTD (lanes_temp+4)(R12), K1, Z9
	VPBROADCASTD (lanes_temp+0)(R12), K1, Z10
	VPBROADCASTD (lanes_temp+12)(R12), K1, Z19
	VPBROADCASTD (lanes_temp+8)(R12), K1, Z20
	VPBROADCASTD (lanes_temp+16)(R12), K1, Z13
	VPBROADCASTD (lanes_temp+28)(R12), K1, Z2
	VPBROADCASTD (lanes_temp+24)(R12), K1, Z3
	VPBROADCASTD (lanes_temp+32)(R12), K1, Z0
	VPBROADCASTD (lanes_temp+36)(R12), K1, Z1
	VMOVDQA32    lanes_plain(R12), K1, Z8 // its sign is next, without neighbors
	KORW         K1, K5, K5
	KORW         K1, K7, K7
	JMP          next

trap:
	REFILL(refill)
	JMP filled

// func refinement16(l *lanes, blocks **laneBlock)
//
// Here the contexts are known before the pass, so a lane goes on to its next unit without a
// pause, while the last symbol of the unit before is still to be decoded. Registers between
// steps, where they differ:
//
//	R14        lanes at the end of their block
//	Z4         states of the contexts: each of a lane's 4 bytes is one
//	Z13        coefficients of the unit that are still to be found
//	Z14, Z15   those in laneKind.high and laneKind.low
//	Z16        ones of the unit
//	Z17        the coefficient that the next symbol is for
//	Z18        ones of the unit before
//	K5         lanes that turned to another unit in the last step
TEXT ·refinement16(SB), NOSPLIT, $0-16
	BEGIN
	VMOVDQA64 lanes_left(R12), Z8
	MOVL      R15, R14
	MOVL      R15, DX
	JMP       service

step:
	VPSHUFB   Z8, Z4, Z25
	DECODE(Z25, Z26, Z27)
	VPCMPEQB  lanes_sixteen(R12), Z8, K2
	VMOVDQU8  Z26, K2, Z4
	VPORD     Z17, Z16, K1, Z16
	VMOVDQA32 Z16, K5, Z18
	VPXORD    Z16, Z16, K5, Z16
	VPTESTNMD lanes_spent(R12), Z2, K2
	KORTESTW  K2, K2
	JNE       trap

filled:
	VPLZCNTD  Z13, Z23
	VMOVDQA64 lanes_first(R12), Z17
	VPSRLVD   Z23, Z17, Z17
	VPXORD    Z17, Z13, Z13
	VPTESTMD  Z17, Z14, K3
	VPTESTMD  Z17, Z15, K4
	VMOVDQA64 lanes_left(R12), Z8
	VPORD     lanes_two(R12), Z8, K3, Z8
	VPORD     lanes_ones(R12), Z8, K4, Z8
	VPTESTNMD Z13, Z13, K5
	VMOVDQA64 Z18, laneSpill_whi(R13)
	KMOVW     K5, DX
	ANDL      lanes_busy(R12), DX
	JEQ       step

service:
	TZCNTL DX, BX
	BLSRL  DX, DX
	MOVL   laneSpill_whi(R13)(BX*4), AX
	MOVQ   lanes_before(R12)(BX*8), R9
	MOVL   AX, (R9)
	MOVQ   lanes_at(R12)(BX*8), R9
	MOVQ   R9, lanes_before(R12)(BX*8)
	MOVQ   lanes_units(R12)(BX*8), CX
	TZCNTQ CX, R10
	JCS    half

unit:
	BLSRQ        CX, CX
	MOVQ         CX, lanes_units(R12)(BX*8)
	MOVQ         lanes_masks(R12)(BX*8), R11
	LEAQ         (laneBlock_older+laneOlder_ones)(R11)(R10*8), R9
	MOVQ         R9, lanes_at(R12)(BX*8)
	KMOVW        lanes_bit(R12)(BX*2), K1
	VPBROADCASTD (laneBlock_older+laneOlder_known)(R11)(R10*8), K1, Z13
	VPBROADCASTD (laneBlock_kind+laneKind_high)(R11)(R10*8), K1, Z14
	VPBROADCASTD (laneBlock_kind+laneKind_low)(R11)(R10*8), K1, Z15

next:
	TESTL DX, DX
	JNE   service
	JMP   step

half:
	MOVQ   lanes_later8(R12)(BX*8), CX
	MOVQ   $0, lanes_later8(R12)(BX*8)
	ADDQ   $512, lanes_masks(R12)(BX*8)
	TZCNTQ CX, R10
	JCC    unit

	// The last symbol of the block is decoded in the next step.
	LEAQ lanes_lost(R12), R9
	MOVQ R9, lanes_at(R12)(BX*8)
	BTSL BX, R14
	JCC  next

	VMOVDQA64 Z0, (lanes_regs+0)(R12)
	VMOVDQA64 Z1, (lanes_regs+64)(R12)
	VMOVDQA64 Z2, (lanes_regs+128)(R12)
	VMOVDQA64 Z3, (lanes_regs+192)(R12)
	VMOVDQA64 Z4, (lanes_regs+256)(R12)
	WHERE((lanes_regs+128)(R12)(BX*4), (lanes_regs+192)(R12)(BX*4))
	MOVQ      lanes_block(R12)(BX*8), R11
	MOVL      (lanes_regs+0)(R12)(BX*4), AX
	MOVL      AX, laneBlock_a(R11)
	MOVL      (lanes_regs+64)(R12)(BX*4), AX
	MOVL      AX, laneBlock_c(R11)
	MOVL      (lanes_regs+256)(R12)(BX*4), AX
	MOVL      AX, laneBlock_refine(R11)
	MOVL      lanes_base(R12)(BX*4), AX
	MOVL      AX, laneBlock_pos(R11)

	MOVQ         lanes_jobs(R12), AX
	CMPQ         AX, lanes_jobsEnd(R12)
	JEQ          over
	MOVQ         (AX), R11
	ADDQ         $8, AX
	MOVQ         AX, lanes_jobs(R12)
	MOVQ         R11, lanes_block(R12)(BX*8)
	MOVQ         R11, lanes_masks(R12)(BX*8)
	BTRL         BX, R14
	SOURCE
	BITS
	MOVQ         AX, lanes_temp(R12)
	KMOVW        lanes_bit(R12)(BX*2), K1
	VPBROADCASTD laneBlock_a(R11), K1, Z0
	VPBROADCASTD laneBlock_c(R11), K1, Z1
	VPBROADCASTD (lanes_temp+4)(R12), K1, Z2
	VPBROADCASTD (lanes_temp+0)(R12), K1, Z3
	VPBROADCASTD laneBlock_refine(R11), K1, Z4
	MOVQ         (laneBlock_again+8)(R11), AX
	MOVQ         AX, lanes_later8(R12)(BX*8)
	MOVQ         (laneBlock_again+0)(R11), CX
	TZCNTQ       CX, R10
	JCC          unit
	JMP          half

over:
	STOP
	JNE next
	VZEROUPPER
	RET

trap:
	REFILL(refill)
	JMP filled
