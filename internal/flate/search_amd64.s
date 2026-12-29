//go:build !purego

#include "go_asm.h"
#include "textflag.h"

// The four bytes at each of eight positions, and the one behind them below nothing.
DATA four<>+0(SB)/8, $0x0403020103020100
DATA four<>+8(SB)/8, $0x0605040305040302
DATA four<>+16(SB)/8, $0x0807060507060504
DATA four<>+24(SB)/8, $0x0a09080709080706
GLOBL four<>(SB), RODATA|NOPTR, $32
DATA fifth<>+0(SB)/8, $0x8080800580808004
DATA fifth<>+8(SB)/8, $0x8080800780808006
DATA fifth<>+16(SB)/8, $0x8080800980808008
DATA fifth<>+24(SB)/8, $0x8080800b8080800a
GLOBL fifth<>(SB), RODATA|NOPTR, $32

DATA counting<>+0(SB)/8, $0x0000000100000000
DATA counting<>+8(SB)/8, $0x0000000300000002
DATA counting<>+16(SB)/8, $0x0000000500000004
DATA counting<>+24(SB)/8, $0x0000000700000006
GLOBL counting<>(SB), RODATA|NOPTR, $32

DATA factors<>+0(SB)/4, $const_hashFactor
DATA factors<>+4(SB)/4, $const_fifthFactor
GLOBL factors<>(SB), RODATA|NOPTR, $8

// Of the group whose positions are chosen from
#define GROUP BP
#define START SI
#define AT BX // position in it from which on to look for a match
// and of the one that is looked up meanwhile
#define AHEAD R12
#define LOOKED R15

#define TABLE DI
#define DONE DX
#define TOK R13
#define HALF R14 // of the buffer at 0(SP), which has the hashes for 32 positions

#define LENGTHS 128(SP) // tokens for those up to 32
#define FRAME 264(SP)
#define COUNT 272(SP)
#define COUNTAHEAD 280(SP)
#define OTHER 288(SP) // the group ahead
#define FULL 296(SP)
#define END 304(SP)

// HASH8 hashes the positions from OFF on.
#define HASH8(OFF, BUF) \
	VBROADCASTI128 OFF(AHEAD)(LOOKED*1), Y0 \
	VPSHUFB        Y14, Y0, Y1              \
	VPSHUFB        Y15, Y0, Y0              \
	VPMULLD        Y13, Y0, Y0              \
	VPMULLD        Y9, Y1, Y1               \
	VPADDD         Y1, Y0, Y0               \
	VMOVDQU        Y0, BUF(SP)(HALF*4)

// LOOK4 takes the entries for four positions out of the table to X, and puts those in N in
// their place, one position after the other.
#define LOOK4(I, N, X) \
	MOVQ    (4*(I))(SP)(HALF*4), R9      \
	SHRXL   CX, R9, R8                   \
	SHRQ    $(64-const_tableBits), R9    \
	VMOVD   (TABLE)(R8*4), X             \
	VMOVD   N, (TABLE)(R8*4)             \
	VPINSRD $1, (TABLE)(R9*4), X, X      \
	VPEXTRD $1, N, (TABLE)(R9*4)         \
	MOVQ    (4*(I)+8)(SP)(HALF*4), R9    \
	SHRXL   CX, R9, R8                   \
	SHRQ    $(64-const_tableBits), R9    \
	VPINSRD $2, (TABLE)(R8*4), X, X      \
	VPEXTRD $2, N, (TABLE)(R8*4)         \
	VPINSRD $3, (TABLE)(R9*4), X, X      \
	VPEXTRD $3, N, (TABLE)(R9*4)

// LOOK8 sets Y to the old entries for eight positions less the new ones. That is the way back,
// if the upper halves are the same.
#define LOOK8(I, Y) \
	VMOVDQU      (4*(I))(SP)(HALF*4), Y2 \
	VPSLLD       $const_tableBits, Y2, Y2 \
	VPBLENDW     $0xaa, Y2, Y11, Y2       \
	VPADDD       Y10, Y11, Y11            \
	LOOK4(I, X2, X0)                      \
	VEXTRACTI128 $1, Y2, X3               \
	LOOK4(I+4, X3, X1)                    \
	VINSERTI128  $1, X1, Y0, Y0           \
	VPSUBD       Y2, Y0, Y

// func searchAVX2(e *Encoder, s *search) (any bool)
TEXT ·searchAVX2(SB), NOSPLIT, $312-17
	MOVB $0, any+16(FP)
	MOVQ e+0(FP), TABLE
	MOVQ s+8(FP), CX
	MOVQ search_in(CX), R8
	MOVQ R8, FRAME
	MOVQ search_end(CX), AX
	ADDQ R8, AX
	MOVQ AX, END
	MOVQ search_done(CX), DONE
	ADDQ R8, DONE
	MOVQ search_next(CX), AHEAD
	ADDQ R8, AHEAD
	MOVQ search_n(CX), AX
	LEAQ Encoder_tokens(TABLE)(AX*4), TOK
	LEAQ (Encoder_tokens+4*const_maxTokens)(TABLE), AX
	MOVQ AX, FULL
	LEAQ Encoder_groups(TABLE), GROUP
	LEAQ group__size(GROUP), AX
	CMPQ search_group(CX), $0
	JEQ  first
	XCHGQ AX, GROUP

first:
	MOVQ AX, OTHER
	MOVQ group_start(GROUP), START
	ADDQ R8, START
	MOVQ group_count(GROUP), AX
	MOVQ AX, COUNT

	LEAQ         ·lengthTokens(SB), CX
	VMOVDQU      4(CX), Y0
	VMOVDQU      36(CX), Y1
	VMOVDQU      68(CX), Y2
	VMOVDQU      100(CX), Y3
	VMOVDQU      Y0, 4+LENGTHS
	VMOVDQU      Y1, 36+LENGTHS
	VMOVDQU      Y2, 68+LENGTHS
	VMOVDQU      Y3, 100+LENGTHS
	VMOVDQU      four<>(SB), Y15
	VMOVDQU      fifth<>(SB), Y14
	VPBROADCASTD factors<>+0(SB), Y13
	VPBROADCASTD factors<>+4(SB), Y9
	MOVL         $0x8000, CX
	VMOVD        CX, X12
	VPBROADCASTW X12, Y12
	VPSRLW       $12, Y12, Y10
	VPSRLD       $16, Y10, Y10
	VPXOR        Y7, Y7, Y7

begin:
	// Start to look up the next group, if that is no matter for the other code.
	XORL    CX, CX
	MOVQ    DONE, AT
	SUBQ    START, AT
	CMOVQLT CX, AT
	CMPQ    AT, AX
	CMOVQGT AX, AT
	MOVQ    AHEAD, R8
	SUBQ    FRAME, R8
	CMPQ    R8, $(const_frame-const_groupSize)
	JGT     return
	MOVQ    END, AX
	SUBQ    AHEAD, AX
	SUBQ    $const_tail, AX
	ANDQ    $-const_stepSize, AX
	JLE     return
	MOVL    $const_groupSize, CX
	CMPQ    AX, CX
	CMOVQGT CX, AX
	MOVQ    AX, COUNTAHEAD
	MOVQ    OTHER, R9
	MOVQ    R8, group_start(R9)
	MOVQ    AX, group_count(R9)
	SHRQ    $3, AX
	MOVB    $1, group_seen(R9)(AX*1)
	VMOVD        R8, X11
	VPBROADCASTD X11, Y11
	VPADDD       counting<>(SB), Y11, Y11
	XORL    LOOKED, LOOKED
	XORL    HALF, HALF
	HASH8(0, 0)
	HASH8(8, 32)

match:
	// Behind the end of the group are other bits, which end the search as well.
	MOVQ   AT, CX
	SHRQ   $3, CX
	MOVL   AT, AX
	ANDL   $7, AX
	SHRXQ  AX, group_seen(GROUP)(CX*1), R8
	TZCNTQ R8, R8
	JCS    gap
	ADDQ   AT, R8
	CMPQ   R8, COUNT
	JGE    ended

	// R9 is where the match begins, R10 how far back what it repeats, and R11 its size.
	MOVWQSX   group_ways(GROUP)(R8*2), R10
	LEAQ      (START)(R8*1), R9
	VMOVDQU   (R9)(R10*1), Y0
	VPCMPEQB  (R9), Y0, Y0
	VPMOVMSKB Y0, R11
	NOTL      R11
	TZCNTL    R11, R11
	JCS       long
	CMPL      R11, $const_minMatch
	JLT       drop

literals:
	VPMOVZXBD (DONE), Y1
	VPMOVZXBD 8(DONE), Y2
	VMOVDQU   Y1, (TOK)
	VMOVDQU   Y2, 32(TOK)
	MOVQ      R9, CX
	SUBQ      DONE, CX
	CMPQ      CX, $16
	JGT       more
	LEAQ      (TOK)(CX*4), TOK

	// The token for the distance: twice the number of extra bits plus the highest bits.
	NOTL   R10
	MOVL   R10, CX
	ORL    $2, CX
	LZCNTL CX, CX
	XORL   $31, CX
	DECL   CX
	SHRXL  CX, R10, AX
	BZHIL  CX, R10, R10
	SHLL   $16, R10
	LEAL   const_distances(R10)(CX*2), R10
	ADDL   AX, R10

	CMPQ R11, $32
	JGT  far
	MOVL LENGTHS(R11*4), CX
	MOVL CX, (TOK)
	MOVL R10, 4(TOK)
	ADDQ $8, TOK
	LEAQ (R9)(R11*1), DONE
	LEAQ (R8)(R11*1), AT

next:
	CMPQ LOOKED, COUNTAHEAD
	JGE  match

look:
	// Hash the 16 positions after these, for the loads below not to wait for that.
	MOVL LOOKED, HALF
	ANDL $16, HALF
	XORL $16, HALF
	HASH8(16, 0)
	HASH8(24, 32)
	XORL $16, HALF
	MOVL $(32-const_tableBits), CX
	LOOK8(0, Y4)
	LOOK8(8, Y5)

	// With 0x8000 on top of it, what is no way back becomes 0 or negative.
	MOVQ         OTHER, R8
	VPACKSSDW    Y5, Y4, Y4
	VPERMQ       $0xd8, Y4, Y4
	VMOVDQU      Y4, group_ways(R8)(LOOKED*2)
	VPADDW       Y12, Y4, Y4
	VPCMPGTW     Y7, Y4, Y4
	VEXTRACTI128 $1, Y4, X5
	VPACKSSWB    X5, X4, X4
	VPMOVMSKB    X4, AX
	MOVQ         LOOKED, R9
	SHRQ         $3, R9
	MOVW         AX, group_seen(R8)(R9*1)
	ADDQ         $const_stepSize, LOOKED
	JMP          match

gap:
	ANDQ $-8, AT
	ADDQ $64, AT
	JMP  next

drop:
	LEAQ 1(R8), AT
	JMP  next

more:
	ADDQ $16, DONE
	ADDQ $64, TOK
	JMP  literals

ended:
	CMPQ LOOKED, COUNTAHEAD
	JLT  look

	// Go on with the other group.
	MOVB    $1, any+16(FP)
	MOVQ    OTHER, AX
	MOVQ    GROUP, OTHER
	MOVQ    AX, GROUP
	MOVQ    AHEAD, START
	MOVQ    COUNTAHEAD, AX
	MOVQ    AX, COUNT
	ADDQ    AX, AHEAD
	MOVQ    START, R8
	SUBQ    DONE, R8
	MOVL    $0, CX
	CMOVQLT CX, R8
	LEAQ    (TOK)(R8*4), R8
	MOVQ    s+8(FP), CX
	XORQ    $1, search_group(CX)
	MOVQ    AHEAD, R9
	SUBQ    FRAME, R9
	MOVQ    R9, search_next(CX)
	CMPQ    AHEAD, DONE
	CMOVQLT DONE, AHEAD
	CMPQ    R8, FULL
	JB      begin

return:
	CMPB any+16(FP), $0
	JEQ  none
	MOVQ s+8(FP), CX
	SUBQ FRAME, DONE
	MOVQ DONE, search_done(CX)
	SUBQ $Encoder_tokens, TOK
	SUBQ TABLE, TOK
	SHRQ $2, TOK
	MOVQ TOK, search_n(CX)

none:
	VZEROUPPER
	RET

far:
	LEAQ ·lengthTokens(SB), CX
	CMPQ R11, $const_maxMatch
	JLE  rest
	MOVL (4*const_maxMatch)(CX), CX
	MOVL CX, (TOK)
	MOVL R10, 4(TOK)
	ADDQ $8, TOK
	ADDQ $const_maxMatch, R9
	SUBQ $const_maxMatch, R11
	JMP  far

rest:
	CMPQ R11, $3
	JLT  covered
	MOVL (CX)(R11*4), CX
	MOVL CX, (TOK)
	MOVL R10, 4(TOK)
	ADDQ $8, TOK
	ADDQ R11, R9

covered:
	// The rest of the group may be, too.
	MOVQ    R9, DONE
	MOVQ    R9, AT
	SUBQ    START, AT
	MOVQ    COUNT, CX
	CMPQ    AT, CX
	CMOVQGT CX, AT
	JMP     next

long:
	// All 32 bytes are the same.
	MOVL $32, R11

more32:
	LEAQ      (R9)(R11*1), CX
	LEAQ      32(CX), AX
	CMPQ      AX, END
	JGT       bytes
	VMOVDQU   (CX)(R10*1), Y0
	VPCMPEQB  (CX), Y0, Y0
	VPMOVMSKB Y0, AX
	XORL      $-1, AX
	JNZ       differs
	ADDQ      $32, R11
	CMPQ      R11, $const_maxRun
	JLT       more32
	JMP       literals

differs:
	TZCNTL AX, AX
	ADDQ   AX, R11
	JMP    literals

bytes:
	LEAQ    (R9)(R11*1), CX
	CMPQ    CX, END
	JGE     literals
	CMPQ    R11, $const_maxRun
	JGE     literals
	MOVBLZX (CX)(R10*1), AX
	CMPB    AX, (CX)
	JNE     literals
	INCQ    R11
	JMP     bytes

// func slideAVX2(table *[1 << tableBits]uint32)
TEXT ·slideAVX2(SB), NOSPLIT, $0-8
	MOVQ         table+0(FP), DI
	MOVL         $const_window, AX
	VMOVD        AX, X1
	VPBROADCASTD X1, Y1
	MOVL         $(4<<const_tableBits), CX

slide:
	VMOVDQU  -64(DI)(CX*1), Y2
	VMOVDQU  -32(DI)(CX*1), Y3
	VPSUBUSW Y1, Y2, Y2
	VPSUBUSW Y1, Y3, Y3
	VMOVDQU  Y2, -64(DI)(CX*1)
	VMOVDQU  Y3, -32(DI)(CX*1)
	SUBQ     $64, CX
	JNZ      slide
	VZEROUPPER
	RET
