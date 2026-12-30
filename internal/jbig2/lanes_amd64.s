//go:build !purego

#include "go_asm.h"
#include "textflag.h"

// decode16 decodes a chunk of pixels in each lane, one pixel after the other in all of them
// at the same time. Registers between two pixels:
//
//	R12          lanes
//	SI, DI       the states of the contexts, and the rows
//	Y0, Y1       A and C
//	Y2, Y3       the bits that follow in the data, and a set one after the last of them
//	Y4           pixels, the last but one in bit 0
//	Z5 to Z8     what the pixel after the next one chooses its pair of states from
//	Y9, Y10      the pair of the next pixel, one state for each value of the last pixel, and
//	             the pair after that. These trade places with every pixel, as do the next ones
//	Y12, Y13     room for the state of the next pixel, and the state of the last one
//	Y29, Y30     context of the last pixel, and room for the next one
//	K1, K2       the last pixel, and room for the next one
//	K5           lanes in which the next pixel has the same pair as the last one
//	K7           and also the same state
//
// States stay in memory as they are until the end of the chunk. What becomes of them is in
// lanes.pairs, where each pixel looks for its context.

// FOUR loads what lanes L to L+3 may need for pixel T.
#define FOUR(T, L, X, Y, Z) \
	MOVWLZX      (lanes_rows+32*(T)+2*(L)+0)(R12), AX            \
	MOVWLZX      (lanes_rows+32*(T)+2*(L)+2)(R12), BX            \
	MOVWLZX      (lanes_rows+32*(T)+2*(L)+4)(R12), CX            \
	MOVWLZX      (lanes_rows+32*(T)+2*(L)+6)(R12), DX            \
	VMOVDQU      ((L+0)*const_laneTable)(SI)(AX*2), X            \
	VINSERTI128  $1, ((L+1)*const_laneTable)(SI)(BX*2), Y, Y     \
	VMOVDQU      ((L+2)*const_laneTable)(SI)(CX*2), X11          \
	VINSERTI128  $1, ((L+3)*const_laneTable)(SI)(DX*2), Y11, Y11 \
	VINSERTI64X4 $1, Y11, Z, Z

#define LOAD(T) \
	FOUR(T, 0, X5, Y5, Z5) \
	FOUR(T, 4, X6, Y6, Z6) \
	FOUR(T, 8, X7, Y7, Z7) \
	FOUR(T, 12, X8, Y8, Z8)

// CHOOSE puts the pairs into P, given the pixels before the last one in H.
#define CHOOSE(H, P) \
	VMOVDQA64  H, Y11               \
	VPTERNLOGD $0xea, Y23, Y24, Y11 \ // Y11 & 7 | lanes.slots
	VPERMT2W   Z6, Z11, Z5          \
	VPERMT2W   Z8, Z11, Z7          \
	VPBLENDD   $0xf0, Y7, Y5, P

// SEEN takes what became of the pair at pixel T of the chunk, if that had the context E.
#define SEEN(T, E, P) \
	VPCMPEQW  (lanes_contexts+32*(T))(R12), E, K3 \
	VMOVDQU16 (lanes_pairs+32*(T))(R12), K3, P

#define SEEN0(E, P)
#define SEEN1(E, P) SEEN(0, E, P)
#define SEEN2(E, P) SEEN1(E, P); SEEN(1, E, P)
#define SEEN3(E, P) SEEN2(E, P); SEEN(2, E, P)
#define SEEN4(E, P) SEEN3(E, P); SEEN(3, E, P)
#define SEEN5(E, P) SEEN4(E, P); SEEN(4, E, P)
#define SEEN6(E, P) SEEN5(E, P); SEEN(5, E, P)
#define SEEN7(E, P) SEEN6(E, P); SEEN(6, E, P)
#define SEEN8(E, P) SEEN7(E, P); SEEN(7, E, P)
#define SEEN9(E, P) SEEN8(E, P); SEEN(8, E, P)
#define SEEN10(E, P) SEEN9(E, P); SEEN(9, E, P)

// STATE takes the state of a pixel from the pair P. K is the pixel before it, which left its
// own state in LAST.
#define STATE(P, S, LAST, K) \
	VMOVDQA64 P, S        \
	VPSRLW    $8, S, K, S \
	VMOVDQU16 LAST, K7, S

// PREPARE finds the state of pixel T, and the pair of the one after it.
//
// The jump makes the processor turn to its cache of decoded instructions again. After a miss
// it would decode all of the straight code from there on, which takes longer.
#define PREPARE(T, SEENT, P, PN, S, LAST, E, EN, K, ENTER) \
	JMP        ENTER                          \
	BYTE       $0xcc                          \
ENTER:                                            \
	STATE(P, S, LAST, K)                      \
	VMOVDQU16  PN, K5, P                      \
	VPADDW     Y25, Y4, K, Y4                 \
	VMOVDQA64  (lanes_rows+32*(T+1))(R12), EN \
	VPTERNLOGD $0xf8, Y24, Y4, EN             \ // EN | Y4 & 7
	CHOOSE(Y4, PN)                            \
	SEENT(EN, PN)                             \
	VPCMPEQW   E, EN, K5                      \
	VPADDW     Y4, Y4, Y4

// DECODE decodes pixel T into KN.
#define DECODE(T, P, S, ZS, E, K, KN) \
	VMOVDQA64 Z16, Z14                   \
	VPERMT2W  Z17, ZS, Z14               \ // Qe
	VMOVDQA64 Z18, Z15                   \
	VPERMT2W  Z19, ZS, Z15               \ // what changes the state
	VPERMB.Z  Z20, ZS, K6, Z31           \ // how far to shift if Qe becomes A
	VPCMPUW   $5, Y14, Y1, K4            \ // C is not below it
	VPSUBW    Y14, Y0, Y0                \
	VPCMPUW   $1, Y14, Y0, K3            \ // but what is left of A is
	VPSUBW    Y14, Y1, K4, Y1            \
	VPSRLW    $12, Y0, Y11               \
	VPERMW    lanes_few(R12), Y11, K4, Y31 \ // how far to shift if not
	VPBLENDMW Y0, Y14, K4, Y0            \
	VPTESTNMW Y22, Y0, K7                \ // the state changes
	KXNORW    K4, K3, K3                 \ // the less probable symbol
	VPSLLVW   Y31, Y0, Y0                \
	VPSHLDVW  Y31, Y2, Y1                \
	VPSHLDVW  Y31, Y3, Y2                \
	VPSLLVW   Y31, Y3, Y3                \
	VPSRLW    $8, Y15, K3, Y15           \
	VPTESTMW  Y21, S, K0                 \
	KXORW     K3, K0, KN                 \
	VPADDW    Y15, S, K7, S              \
	VPBLENDMW Y27, Y26, K, Y11           \
	VPERMT2B  S, Y11, P                  \ // the new state takes the place of the old one
	VMOVDQA64 E, (lanes_contexts+32*(T))(R12) \
	VMOVDQA64 P, (lanes_pairs+32*(T))(R12)    \
	KMOVW     K7, (lanes_changed+2*(T))(R12)  \
	KXNORW    KN, K, K7                  \
	KANDW     K5, K7, K7

#define EVEN(T, SEENT, ENTER) \
	PREPARE(T, SEENT, Y9, Y10, Y12, Y13, Y29, Y30, K1, ENTER)

#define ODD(T, SEENT, ENTER) \
	PREPARE(T, SEENT, Y10, Y9, Y13, Y12, Y30, Y29, K2, ENTER)

// ABOVE makes what the rows above add to the contexts of pixels 4*G to 4*G+3, from the pixels
// that lanes.above has.
#define ABOVE(G) \
	VMOVDQA64      (lanes_turn+64*(G))(R12), Z31          \
	VPMULTISHIFTQB (lanes_above+0)(R12), Z31, Z14         \
	VPMULTISHIFTQB (lanes_above+64)(R12), Z31, Z15        \
	VPANDQ         lanes_around(R12), Z14, Z14            \
	VPANDQ         lanes_around(R12), Z15, Z15            \
	VPSLLW         $2, Z14, Z14                           \
	VPSLLW         $2, Z15, Z15                           \
	VMOVDQA64      (lanes_mix+0)(R12), Z11                \
	VPERMI2W       Z15, Z14, Z11                          \
	VPCMPW         $2, (lanes_steps+128*(G))(R12), Z28, K3 \
	VMOVDQU16      lanes_beyond(R12), K3, Z11             \
	VMOVDQA64      Z11, (lanes_rows+128*(G))(R12)         \
	VMOVDQA64      (lanes_mix+64)(R12), Z11               \
	VPERMI2W       Z15, Z14, Z11                          \
	VPCMPW         $2, (lanes_steps+128*(G)+64)(R12), Z28, K3 \
	VMOVDQU16      lanes_beyond(R12), K3, Z11             \
	VMOVDQA64      Z11, (lanes_rows+128*(G)+64)(R12)

// RECORD loads what laneRow left for the pixels from Z14 on. Z13 is the place of the first
// bit.
#define RECORD4(L0, L1, L2, L3, X, Y, Z) \
	MOVL         (lanes_temp+4*(L0))(R12), AX   \
	MOVL         (lanes_temp+4*(L1))(R12), BX   \
	MOVL         (lanes_temp+4*(L2))(R12), CX   \
	MOVL         (lanes_temp+4*(L3))(R12), DX   \
	VMOVDQU      (DI)(AX*1), X                  \
	VINSERTI128  $1, (DI)(BX*1), Y, Y           \
	VMOVDQU      (DI)(CX*1), X11                \
	VINSERTI128  $1, (DI)(DX*1), Y11, Y11       \
	VINSERTI64X4 $1, Y11, Z, Z

#define RECORD \
	VPADDD    lanes_lead(R12), Z14, Z13   \
	VPSRLD    $3, Z13, Z12                \
	VPSLLD    $2, Z12, Z12                \
	VPADDD    lanes_record(R12), Z12, Z12 \
	VMOVDQA64 Z12, lanes_temp(R12)        \
	RECORD4(0, 2, 4, 6, X5, Y5, Z5)       \
	RECORD4(1, 3, 5, 7, X6, Y6, Z6)       \
	RECORD4(8, 10, 12, 14, X7, Y7, Z7)    \
	RECORD4(9, 11, 13, 15, X8, Y8, Z8)

// DATA2 loads 8 bytes of data for lanes L and L+1.
#define DATA2(L, X) \
	MOVL    (lanes_temp+4*(L)+0)(R12), AX \
	MOVQ    (lanes_data+8*(L)+0)(R12), BX \
	MOVL    (lanes_temp+4*(L)+4)(R12), CX \
	MOVQ    (lanes_data+8*(L)+8)(R12), DX \
	VMOVQ   (BX)(AX*1), X                 \
	VPINSRQ $1, (DX)(CX*1), X, X

// PUT writes the pixels of lane L.
#define PUT(L) \
	MOVL (lanes_place+4*(L))(R12), AX \
	MOVL (lanes_temp+4*(L))(R12), BX  \
	XORL BX, (DI)(AX*1)

#define PUT4(L) \
	PUT(L+0) \
	PUT(L+1) \
	PUT(L+2) \
	PUT(L+3)

// KEEP writes the states that pixels 4*G to 4*G+3 changed.
#define KEEP(G, NEXT, DONE) \
	MOVQ    (lanes_changed+8*(G))(R12), AX            \
	TESTQ   AX, AX                                    \
	JEQ     DONE                                      \
NEXT:                                                     \
	TZCNTQ  AX, BX                                    \
	MOVWLZX (lanes_contexts+128*(G))(R12)(BX*2), CX   \
	MOVWLZX (lanes_pairs+128*(G))(R12)(BX*2), DX      \
	MOVQ    lanes_tables(R12)(BX*8), BX               \
	MOVW    DX, (BX)(CX*2)                            \
	BLSRQ   AX, AX                                    \
	JNE     NEXT                                      \
DONE:

// func decode16(l *lanes, tables, rows *uint8) (done uint32)
TEXT ·decode16(SB), NOSPLIT, $0-28
	MOVQ      l+0(FP), R12
	MOVQ      tables+8(FP), SI
	MOVQ      rows+16(FP), DI
	VMOVDQA64 (lanes_qe+0)(R12), Z16
	VMOVDQA64 (lanes_qe+64)(R12), Z17
	VMOVDQA64 (lanes_next+0)(R12), Z18
	VMOVDQA64 (lanes_next+64)(R12), Z19
	VMOVDQA64 lanes_zeros(R12), Z20
	VMOVDQA64 lanes_flip(R12), Y21
	VMOVDQA64 lanes_half(R12), Y22
	VMOVDQA64 lanes_slots(R12), Y23
	VMOVDQA64 (lanes_steps+32*7)(R12), Y24
	VMOVDQA64 (lanes_steps+32*1)(R12), Y25
	VMOVDQA64 lanes_put0(R12), Y26
	VMOVDQA64 lanes_put1(R12), Y27
	MOVQ      $0x5555555555555555, AX
	KMOVQ     AX, K6
	VMOVDQA64 lanes_a(R12), Y0
	VMOVDQA64 lanes_c(R12), Y1
	VMOVDQA64 lanes_d1(R12), Y2
	VMOVDQA64 lanes_d2(R12), Y3
	VMOVDQA64 lanes_last(R12), Y4
	VMOVDQA64 lanes_x(R12), Z14
	RECORD

	PCALIGN $64 // on other places in a cache line it takes up to 5% longer

chunk:
	// Pixels of the row above and of the one before it, from three before the first one on, in
	// the lower and the upper half of a qword
	VMOVDQA64     lanes_split(R12), Z9
	VPSHUFB       Z9, Z5, Z5
	VPSHUFB       Z9, Z6, Z6
	VPSHUFB       Z9, Z7, Z7
	VPSHUFB       Z9, Z8, Z8
	VPUNPCKLQDQ   Z6, Z5, Z10
	VPUNPCKHQDQ   Z6, Z5, Z5
	VPUNPCKLQDQ   Z8, Z7, Z6
	VPUNPCKHQDQ   Z8, Z7, Z7
	VPANDD        lanes_c7(R12), Z13, Z12
	VPMOVZXDQ     Y12, Z8
	VEXTRACTI64X4 $1, Z12, Y9
	VPMOVZXDQ     Y9, Z9
	VPSLLVQ       Z8, Z10, Z10
	VPSLLVQ       Z9, Z6, Z6
	VMOVDQA64     Z10, (lanes_above+0)(R12)
	VMOVDQA64     Z6, (lanes_above+64)(R12)

	// Pixels left in the row
	VMOVDQA64    lanes_width(R12), Z8
	VPSUBD       Z14, Z8, Z8
	VPMOVDW      Z8, Y8
	VINSERTI64X4 $1, Y8, Z8, Z28
	ABOVE(0)
	ABOVE(1)
	VMOVDQA64    lanes_x(R12), Z14

	// Which of those decoded count, the ones above them, and where they go
	VPMINUW    (lanes_steps+32*const_laneSteps)(R12), Y28, Y8
	VMOVDQA64  lanes_sixteen(R12), Y9
	VPSUBW     Y8, Y9, Y9
	VPTERNLOGD $0xff, Y8, Y8, Y8
	VPSLLVW    Y9, Y8, Y8
	VMOVDQA64  Y8, lanes_valid(R12)
	VPSLLQ     $3, Z10, Z10
	VPSLLQ     $3, Z6, Z6
	VMOVDQA64  lanes_upper(R12), Z8
	VPERMI2W   Z6, Z10, Z8
	VMOVDQA64  Y8, lanes_old(R12)
	VPSRLD     $3, Z14, Z8
	VPADDD     lanes_row(R12), Z8, Z8
	VMOVDQA64  Z8, lanes_place(R12)
	VPANDD     lanes_c7(R12), Z14, Z8
	VMOVDQA64  lanes_c16(R12), Z9
	VPSUBD     Z8, Z9, Z9
	VMOVDQA64  Z9, lanes_shift(R12)

	// How long the run is that may begin after them: up to the next pixel with mixed ones
	// around it, which is in sight or in the last word of the record
	VMOVDQA64 lanes_even(R12), Z8
	VPERMI2D  Z7, Z5, Z8
	VMOVDQA64 lanes_odd(R12), Z9
	VPERMI2D  Z7, Z5, Z9
	VPADDD    lanes_cT(R12), Z12, Z12
	VPSLLVD   Z12, Z8, Z8
	VPTESTNMD Z8, Z8, K1
	VPLZCNTD  Z8, Z8
	VPANDND   lanes_c8(R12), Z13, Z13
	VPSRLVD   Z13, Z9, Z9
	VPANDD    lanes_cffff(R12), Z9, Z9
	VPADDD    lanes_cT(R12), Z14, Z14
	VPSUBD    Z14, Z9, K1, Z8
	VPXORD    Y9, Y9, Y9
	VPMAXSD   Z9, Z8, Z8
	VPMOVDW   Z8, Y8
	VMOVDQA64 Y8, lanes_run(R12)

	// The next 31 bits of the data
	VPMOVZXWD     Y2, Z8
	VPMOVZXWD     Y3, Z9
	VPSLLD        $16, Z8, Z8
	VPORD         Z9, Z8, Z8
	VPTERNLOGD    $0xff, Z9, Z9, Z9
	VPADDD        Z9, Z8, Z9
	VPANDND       Z9, Z8, Z8
	VPOPCNTD      Z8, Z8
	VPADDD        lanes_pos(R12), Z8, Z8
	VMOVDQA64     Z8, lanes_pos(R12)
	VPMINUD       lanes_end(R12), Z8, Z8
	VPSRLD        $3, Z8, Z9
	VMOVDQA64     Z9, lanes_temp(R12)
	VPANDD        lanes_c7(R12), Z8, Z8
	DATA2(0, X9)
	DATA2(2, X10)
	DATA2(4, X11)
	DATA2(6, X12)
	DATA2(8, X13)
	DATA2(10, X14)
	DATA2(12, X15)
	DATA2(14, X5)
	VINSERTI128   $1, X10, Y9, Y9
	VINSERTI128   $1, X12, Y11, Y11
	VINSERTI64X4  $1, Y11, Z9, Z9
	VINSERTI128   $1, X14, Y13, Y13
	VINSERTI128   $1, X5, Y15, Y15
	VINSERTI64X4  $1, Y15, Z13, Z13
	VPSHUFB       lanes_swap8(R12), Z9, Z9
	VPSHUFB       lanes_swap8(R12), Z13, Z13
	VPMOVZXDQ     Y8, Z10
	VEXTRACTI64X4 $1, Z8, Y8
	VPMOVZXDQ     Y8, Z8
	VPSLLVQ       Z10, Z9, Z9
	VPSLLVQ       Z8, Z13, Z13
	VMOVDQA64     lanes_take(R12), Z2
	VPERMI2W      Z13, Z9, Z2
	VEXTRACTI64X4 $1, Z2, Y3
	VPORD         Y25, Y3, Y3
	VMOVDQA64     Y2, lanes_d1(R12)
	VMOVDQA64     Y3, lanes_d2(R12)

	LOAD(0)
	VPTESTMW   Y25, Y4, K1
	VPSRLW     $1, Y4, Y14
	VMOVDQA64  lanes_rows(R12), Y29
	VPTERNLOGD $0xf8, Y24, Y14, Y29
	CHOOSE(Y14, Y9)
	VPADDW     Y14, Y14, Y4
	KXORW      K5, K5, K5
	KXORW      K7, K7, K7
	LOAD(1)

	EVEN(0, SEEN0, pixel0)
	LOAD(2)
	DECODE(0, Y9, Y12, Z12, Y29, K1, K2)
	ODD(1, SEEN1, pixel1)
	LOAD(3)
	DECODE(1, Y10, Y13, Z13, Y30, K2, K1)
	EVEN(2, SEEN2, pixel2)
	LOAD(4)
	DECODE(2, Y9, Y12, Z12, Y29, K1, K2)
	ABOVE(2)
	ODD(3, SEEN3, pixel3)
	LOAD(5)
	DECODE(3, Y10, Y13, Z13, Y30, K2, K1)
	EVEN(4, SEEN4, pixel4)
	LOAD(6)
	DECODE(4, Y9, Y12, Z12, Y29, K1, K2)
	ODD(5, SEEN5, pixel5)
	LOAD(7)
	DECODE(5, Y10, Y13, Z13, Y30, K2, K1)
	EVEN(6, SEEN6, pixel6)
	LOAD(8)
	DECODE(6, Y9, Y12, Z12, Y29, K1, K2)
	ABOVE(3)
	ODD(7, SEEN7, pixel7)
	LOAD(9)
	DECODE(7, Y10, Y13, Z13, Y30, K2, K1)
	EVEN(8, SEEN8, pixel8)
	LOAD(10)
	DECODE(8, Y9, Y12, Z12, Y29, K1, K2)
	ODD(9, SEEN9, pixel9)
	LOAD(11)
	DECODE(9, Y10, Y13, Z13, Y30, K2, K1)
	EVEN(10, SEEN10, pixel10)
	LOAD(12)
	DECODE(10, Y9, Y12, Z12, Y29, K1, K2)
	ODD(11, SEEN8, pixel11) // for what comes after it, others cannot matter
	DECODE(11, Y10, Y13, Z13, Y30, K2, K1)

	// A lane that has used up its bits does not count, and so nothing of the chunk does.
	VPORD     Y2, Y3, Y11
	VPTESTNMW Y11, Y11, K3
	KMOVW     K3, AX
	TESTL     AX, AX
	JNE       short

	// Where the next pixel has only ones of its likely color around it, skip those that are
	// certain to have it, too.
	STATE(Y9, Y12, Y13, K1)
	VPADDW     Y25, Y4, K1, Y4
	VPTESTMW   Y21, Y12, K0
	VPTESTNMW  Y29, Y29, K3
	KORW       K1, K0, K4
	KANDNW     K3, K4, K3
	VPCMPEQW   lanes_black(R12), Y29, K5
	KANDW      K1, K0, K4
	KANDW      K5, K4, K4
	KORW       K3, K4, K3
	VPSUBW     Y22, Y0, Y14
	VPMINUW    Y1, Y14, Y14
	VMOVDQA64  (lanes_share+0)(R12), Z15
	VPERMT2W   (lanes_share+64)(R12), Z12, Z15
	VPMULHUW   Y15, Y14, Y14
	VPMINUW.Z  lanes_run(R12), Y14, K3, Y14
	VMOVDQA64  Z16, Z15
	VPERMT2W   Z17, Z12, Z15
	VPMULLW    Y15, Y14, Y15
	VPSUBW     Y15, Y0, Y0
	VPSUBW     Y15, Y1, Y1
	VPMOVZXWD  Y14, Z14
	VPADDD     lanes_cT(R12), Z14, Z14
	VPADDD     lanes_x(R12), Z14, Z14
	VPMINUD    lanes_width(R12), Z14, Z14
	VMOVDQA64  Z14, lanes_x(R12)
	VMOVDQA64  Y0, lanes_a(R12)
	VMOVDQA64  Y1, lanes_c(R12)
	VMOVDQA64  Y4, lanes_last(R12)
	RECORD

	// The row still has the pixels of the one above. Change those that differ.
	VPSLLW     $(16-const_laneSteps), Y4, Y9
	VMOVDQA64  lanes_old(R12), Y10
	VPTERNLOGD $0x28, lanes_valid(R12), Y10, Y9 // (Y9 ^ Y10) & lanes.valid
	VPMOVZXWD  Y9, Z9
	VPSLLVD    lanes_shift(R12), Z9, Z9
	VPSHUFB    lanes_swap4(R12), Z9, Z9
	VMOVDQA64  Z9, lanes_temp(R12)
	VPORD      lanes_differ(R12), Z9, Z9
	VMOVDQA64  Z9, lanes_differ(R12)
	PUT4(0)
	PUT4(4)
	PUT4(8)
	PUT4(12)
	KEEP(0, keep0, kept0)
	KEEP(1, keep1, kept1)
	KEEP(2, keep2, kept2)

	VPCMPUD $5, lanes_width(R12), Z14, K3
	KMOVW   K3, AX
	ANDL    lanes_busy(R12), AX
	JEQ     chunk
	VMOVDQA64 Y2, lanes_d1(R12)
	VMOVDQA64 Y3, lanes_d2(R12)
	MOVL    AX, done+24(FP)
	VZEROUPPER
	RET

short:
	SHLL $16, AX
	MOVL AX, done+24(FP)
	VZEROUPPER
	RET

// func laneRow(l *lanes, row, above, before, edge, record *uint8, dst *uint64, words, vectors int)
//
// This goes from right to left. Z0 to Z2 have what was found to the right, and Z3 the first
// pixel there with mixed ones around it.
TEXT ·laneRow(SB), NOSPLIT, $0-72
	MOVQ         l+0(FP), R12
	MOVQ         row+8(FP), SI
	MOVQ         above+16(FP), DI
	MOVQ         before+24(FP), R8
	MOVQ         edge+32(FP), R9
	MOVQ         record+40(FP), R10
	MOVQ         dst+48(FP), R11
	VPBROADCASTQ words+56(FP), Z31
	MOVQ         vectors+64(FP), CX
	VPBROADCASTQ CX, Z28
	VPSLLQ       $3, Z28, Z28
	VPADDQ       lanes_numbers(R12), Z28, Z28 // numbers of the words in dst
	SHLQ         $6, CX
	LEAL         (CX*8), AX
	VPBROADCASTW AX, Z27
	VPADDW       lanes_pixels(R12), Z27, Z27 // first pixel of each 16
	VMOVDQA64    lanes_swap8(R12), Z20
	VMOVDQA64    lanes_mirror(R12), Z21
	VPTERNLOGD   $0xff, Z22, Z22, Z22
	VMOVDQA64    lanes_halves(R12), Z23
	VMOVDQA64    lanes_upTo(R12), Z24
	VMOVDQA64    lanes_spread(R12), Z25
	VMOVDQA64    lanes_spread2(R12), Z26
	MOVL         $0xffff0000, AX
	KMOVD        AX, K3
	VPXORQ       Z0, Z0, Z0
	VPXORQ       Z1, Z1, Z1
	VPXORQ       Z2, Z2, Z2
	VPXORQ       Z3, Z3, Z3

loop:
	SUBQ      $64, CX
	VPSUBQ    lanes_eights(R12), Z28, Z28
	VPSUBW    lanes_c512(R12), Z27, Z27
	VMOVDQU64 (SI)(CX*1), Z5
	VPSHUFB   Z20, Z5, Z5
	VMOVDQU64 (R8)(CX*1), Z6
	VMOVDQU64 Z5, (DI)(CX*1)
	VALIGNQ   $1, Z5, Z0, Z7
	VPCMPQ    $1, Z31, Z28, K2
	VMOVDQU64 Z7, K2, (R11)(CX*1)
	VMOVDQA64 Z5, Z0

	// Where a pixel differs from the next one or from that of the other row
	VPSHLDQ    $1, Z7, Z5, Z7
	VPTERNLOGQ $0x7e, Z7, Z6, Z5

	// and where one of the next five does, which mixes the pixels around the third
	VALIGNQ    $1, Z5, Z1, Z7
	VMOVDQA64  Z5, Z1
	VPSHLDQ    $1, Z7, Z5, Z8
	VPSHLDQ    $2, Z7, Z5, Z9
	VPTERNLOGQ $0xfe, Z8, Z9, Z5
	VALIGNQ    $1, Z5, Z2, Z7
	VMOVDQA64  Z5, Z2
	VPSHLDQ    $3, Z7, Z5, Z7
	VPTERNLOGQ $0xfe, (R9)(CX*1), Z7, Z5

	// The first one of these after each 16 pixels
	VPSHUFB         Z20, Z5, Z7
	VGF2P8AFFINEQB  $0, Z21, Z7, Z7
	VPADDW          Z22, Z7, Z8
	VPANDNQ         Z8, Z7, Z8
	VPOPCNTW        Z8, Z8
	VPADDW          Z27, Z8, Z8
	VPTESTMW        Z7, Z7, K1
	VMOVDQA64       Z3, Z9
	VPCOMPRESSW     Z8, K1, Z9
	KMOVD           K1, AX
	VPBROADCASTD    AX, Z10
	VPSHUFB         Z23, Z10, Z10
	VPANDQ          Z24, Z10, Z10
	VPOPCNTW        Z10, Z10
	MOVWLZX         AX, AX
	POPCNTL         AX, AX
	VPBROADCASTW    AX, Z11
	VPADDW          Z11, Z10, K3, Z10
	VPERMI2W        Z3, Z9, Z10
	VPBROADCASTW    X9, Z3

	VPERMB     Z0, Z25, Z7
	VPERMB     Z6, Z25, Z8
	VPERMB     Z5, Z25, Z9
	VPERMW     Z10, Z26, Z10
	VPUNPCKLBW Z8, Z7, Z11
	VPUNPCKHBW Z8, Z7, Z7
	VPUNPCKLBW Z10, Z9, Z12
	VPUNPCKHBW Z10, Z9, Z9
	VPUNPCKLWD Z12, Z11, Z8
	VPUNPCKHWD Z12, Z11, Z11
	VPUNPCKLWD Z9, Z7, Z12
	VPUNPCKHWD Z9, Z7, Z7
	VMOVDQU64  Z8, 0(R10)(CX*4)
	VMOVDQU64  Z11, 64(R10)(CX*4)
	VMOVDQU64  Z12, 128(R10)(CX*4)
	VMOVDQU64  Z7, 192(R10)(CX*4)
	TESTQ      CX, CX
	JNE        loop
	VZEROUPPER
	RET

// func laneStates(dst, src *uint8, to *[128]uint8)
TEXT ·laneStates(SB), NOSPLIT, $0-24
	MOVQ      dst+0(FP), DI
	MOVQ      src+8(FP), SI
	MOVQ      to+16(FP), AX
	VMOVDQU64 0(AX), Z0
	VMOVDQU64 64(AX), Z1
	MOVL      $1024, CX

loop:
	VMOVDQU64 (SI), Z2
	VPERMI2B  Z1, Z0, Z2
	VMOVDQU64 Z2, (DI)
	ADDQ      $64, SI
	ADDQ      $64, DI
	DECL      CX
	JNE       loop
	VZEROUPPER
	RET
