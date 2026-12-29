//go:build !purego

#include "go_asm.h"
#include "textflag.h"

// unpacked undoes the order in which packing two vectors leaves their quad words.
DATA unpacked<>+0(SB)/8, $0
DATA unpacked<>+8(SB)/8, $2
DATA unpacked<>+16(SB)/8, $4
DATA unpacked<>+24(SB)/8, $6
DATA unpacked<>+32(SB)/8, $1
DATA unpacked<>+40(SB)/8, $3
DATA unpacked<>+48(SB)/8, $5
DATA unpacked<>+56(SB)/8, $7
GLOBL unpacked<>(SB), RODATA|NOPTR, $64

DATA numbers<>+0(SB)/8, $0x0003000200010000
DATA numbers<>+8(SB)/8, $0x0007000600050004
DATA numbers<>+16(SB)/8, $0x000b000a00090008
DATA numbers<>+24(SB)/8, $0x000f000e000d000c
DATA numbers<>+32(SB)/8, $0x0013001200110010
DATA numbers<>+40(SB)/8, $0x0017001600150014
DATA numbers<>+48(SB)/8, $0x001b001a00190018
DATA numbers<>+56(SB)/8, $0x001f001e001d001c
GLOBL numbers<>(SB), RODATA|NOPTR, $64

// reversal is the matrix that turns bytes around, and swapped changes the bytes of words.
DATA reversal<>+0(SB)/8, $0x8040201008040201
GLOBL reversal<>(SB), RODATA|NOPTR, $8
DATA swapped<>+0(SB)/8, $0x0607040502030001
DATA swapped<>+8(SB)/8, $0x0e0f0c0d0a0b0809
GLOBL swapped<>(SB), RODATA|NOPTR, $16

// SUM sets R to the sum of the 16 double words in Z24.
#define SUM(R) \
	VEXTRACTI64X4 $1, Z24, Y0   \
	VPADDD        Y0, Y24, Y0   \
	VEXTRACTI128  $1, Y0, X1    \
	VPADDD        X1, X0, X0    \
	VPSHUFD       $0xee, X0, X1 \
	VPADDD        X1, X0, X0    \
	VPSHUFD       $0x55, X0, X1 \
	VPADDD        X1, X0, X0    \
	VMOVD         X0, R

// Where the frame has what it has for each symbol, in 16 bits.
#define KEYS 0
#define SIZES 576
#define FIRST 1152
#define THEN 1792

// TAKE doubles the space of the symbol that SI points at if there is as much left.
#define TAKE \
	MOVWLZX (SI), AX              \
	MOVWLZX SIZES(BX)(AX*2), DX   \
	XORL    CX, CX                \
	CMPL    DX, R9                \
	SETLS   CL                    \
	SUBB    CL, (DI)(AX*1)        \
	NEGL    CX                    \
	ANDL    CX, DX                \
	SUBL    DX, R9                \
	ADDW    DX, SIZES(BX)(AX*2)   \
	ADDQ    $2, SI

// func lengthsAVX512(freq *uint32, lens *uint8, groups, limit int) (used int)
//
//	BX   aligned frame
//	CX   size of a list with 16 bits for each symbol
//	R8   limit
//	R9   space that is left
//	R11  number of the highest bit that every symbol counts with at least, plus oneBias
//	R12  binary logarithm of the space, where such a symbol takes one
//	R13  value of the bits behind the highest one, from which on symbols get twice as much
//	Z30, Z29  words of 1 and restMask
TEXT ·lengthsAVX512(SB), 0, $2496-40
	MOVQ       freq+0(FP), SI
	MOVQ       lens+8(FP), DI
	MOVQ       groups+16(FP), CX
	MOVQ       limit+24(FP), R8
	SHLQ       $6, CX
	LEAQ       63(SP), BX
	ANDQ       $-64, BX
	VPTERNLOGD $0xff, Z31, Z31, Z31
	VPSRLW     $15, Z31, Z30
	VPSRLW     $(16-const_restBits), Z31, Z29
	VMOVDQU64  unpacked<>(SB), Z28
	VPXORD     Z27, Z27, Z27
	XORL       AX, AX
	XORL       R10, R10

keys:
	VCVTUDQ2PS (SI)(AX*2), Z0
	VCVTUDQ2PS 64(SI)(AX*2), Z1
	VPSRLD     $(23-const_restBits), Z0, Z0
	VPSRLD     $(23-const_restBits), Z1, Z1
	VPACKUSDW  Z1, Z0, Z0
	VPERMQ     Z0, Z28, Z0
	VPTESTMW   Z0, Z0, K1
	VMOVDQA64  Z0, KEYS(BX)(AX*1)
	VPMAXUW    Z0, Z27, Z27
	KMOVD      K1, DX
	POPCNTL    DX, DX
	ADDL       DX, R10
	ADDQ       $64, AX
	CMPQ       AX, CX
	JNE        keys
	MOVQ       R10, used+32(FP)
	CMPL       R10, $2
	JLT        done

	// The space is more than what the most frequent one takes.
	VEXTRACTI64X4 $1, Z27, Y0
	VPMAXUW       Y0, Y27, Y0
	VEXTRACTI128  $1, Y0, X1
	VPMAXUW       X1, X0, X0
	VPXORD        X31, X0, X0
	VPHMINPOSUW   X0, X0
	VMOVD         X0, DX
	NOTL          DX
	MOVWLZX       DX, DX
	SHRL          $const_restBits, DX
	INCL          DX
	SUBL          R8, DX
	MOVL          $const_oneBias, R11
	CMPL          DX, R11
	CMOVLGT       DX, R11

fit:
	MOVL         R11, DX
	SHLL         $const_restBits, DX
	VPBROADCASTW DX, Z26
	VPBROADCASTW R11, Z25
	VPXORD       Z24, Z24, Z24
	XORL         AX, AX

sizes:
	VMOVDQA64  KEYS(BX)(AX*1), Z0
	VPTESTMW   Z0, Z0, K1
	VPMAXUW.Z  Z26, Z0, K1, Z0
	VMOVDQA64  Z0, KEYS(BX)(AX*1)
	VPSRLW     $const_restBits, Z0, Z0
	VPSUBW     Z25, Z0, Z0
	VPSLLVW.Z  Z0, Z30, K1, Z0
	VMOVDQA64  Z0, SIZES(BX)(AX*1)
	VPMADDWD   Z30, Z0, Z0
	VPADDD     Z0, Z24, Z24
	ADDQ       $64, AX
	CMPQ       AX, CX
	JNE        sizes
	SUM(DX)
	LEAL       -1(DX), AX
	LZCNTL     AX, AX
	MOVL       $32, R12
	SUBL       AX, R12
	CMPL       R12, R8
	JLE        fits
	ADDL       R12, R11
	SUBL       R8, R11
	JMP        fit

fits:
	MOVL  $1, R9
	SHLXL R12, R9, R9
	SUBL  DX, R9
	MOVL  $(const_restMask+1), R13
	XORL  R14, R14
	MOVL  $((const_restMask+1)/2), R15

search:
	// Can those from R10 on get twice as much?
	MOVL         R13, R10
	SUBL         R15, R10
	VPBROADCASTW R10, Z0
	VPXORD       Z24, Z24, Z24
	XORL         AX, AX

takes:
	VPANDQ   KEYS(BX)(AX*1), Z29, Z1
	VPCMPUW  $5, Z0, Z1, K1
	VPADDW   SIZES(BX)(AX*1), Z24, K1, Z24
	ADDQ     $64, AX
	CMPQ     AX, CX
	JNE      takes
	VPMADDWD Z30, Z24, Z24
	SUM(DX)
	CMPL     DX, R9
	CMOVLLS  DX, R14
	CMOVLLS  R10, R13
	SHRL     $1, R15
	JNE      search

	SUBL         R14, R9
	DECL         R13
	VPBROADCASTW R13, Z0
	LEAL         (R11)(R12*1), DX
	VPBROADCASTW DX, Z1
	VPBROADCASTW R9, Z2
	VMOVDQU64    numbers<>(SB), Z3
	VPSLLW       $5, Z30, Z4
	LEAQ         FIRST(BX), R10
	LEAQ         THEN(BX), R11
	XORL         AX, AX

lens:
	VMOVDQA64     KEYS(BX)(AX*1), Z5
	VPTESTMW      Z5, Z5, K1
	VPSRLW        $const_restBits, Z5, Z6
	VPANDQ        Z29, Z5, Z5
	VPCMPUW       $6, Z0, Z5, K1, K2
	VPCMPEQW      Z0, Z5, K1, K3
	VPSUBW.Z      Z6, Z1, K1, Z6
	VPADDW        Z31, Z6, K2, Z6
	VPMOVWB       Z6, Y6
	VMOVDQU       Y6, (DI)
	VMOVDQA64     SIZES(BX)(AX*1), Z7
	VPADDW        Z7, Z7, K2, Z7
	VMOVDQA64     Z7, SIZES(BX)(AX*1)
	VPCMPUW       $2, Z2, Z7, K1, K4
	KANDD         K4, K3, K3
	VPCOMPRESSW.Z Z3, K3, Z5
	VPCOMPRESSW.Z Z3, K4, Z6
	VMOVDQU64     Z5, (R10)
	VMOVDQU64     Z6, (R11)
	KMOVD         K3, DX
	POPCNTL       DX, DX
	LEAQ          (R10)(DX*2), R10
	KMOVD         K4, DX
	POPCNTL       DX, DX
	LEAQ          (R11)(DX*2), R11
	VPADDW        Z4, Z3, Z3
	ADDQ          $32, DI
	ADDQ          $64, AX
	CMPQ          AX, CX
	JNE           lens

	// Those at the limit come first.
	MOVQ lens+8(FP), DI
	LEAQ FIRST(BX), SI
	CMPQ SI, R10
	JEQ  again

first:
	TAKE
	CMPQ SI, R10
	JNE  first

again:
	LEAQ THEN(BX), SI

then:
	TESTL R9, R9
	JEQ   done
	CMPQ  SI, R11
	JEQ   again
	TAKE
	JMP   then

done:
	VZEROUPPER
	RET

// PLACE gives the symbols of group I whose length is in Y1 the next codes in Z2.
#define PLACE(I, CODES) \
	VPCMPEQB     (32*I)(SI), Y1, K1 \
	KMOVD        K1, AX             \
	VPEXPANDW    Z2, K1, CODES      \
	POPCNTL      AX, AX             \
	SHLXL        R10, AX, AX        \
	VPBROADCASTW AX, Z3             \
	VPADDW       Z3, Z2, Z2

// STORE stores the codes and sizes of group I.
#define STORE(I, CODES) \
	VGF2P8AFFINEQB.BCST $0, reversal<>(SB), CODES, CODES \
	VPSHUFB   Z28, CODES, CODES                          \
	VMOVDQU64 CODES, (64*I)(DI)                          \
	VMOVDQU   (32*I)(SI), Y3                             \
	VPADDB    (32*I)(R12), Y3, Y3                        \
	VMOVDQU   Y3, (32*I)(R11)

// func assignAVX512(lens *uint8, bits *uint16, all, extra *uint8, groups int)
//
//	R9   a bit for each length that is left
//	R10  how far the codes for the current one are shifted
//	Z2   the next codes, which have their first bit on top
TEXT ·assignAVX512(SB), NOSPLIT, $0-40
	MOVQ       lens+0(FP), SI
	MOVQ       bits+8(FP), DI
	MOVQ       all+16(FP), R11
	MOVQ       extra+24(FP), R12
	MOVQ       groups+32(FP), CX
	VPTERNLOGD $0xff, Z31, Z31, Z31
	VPSRLW     $15, Z31, Z30
	VMOVDQU64  numbers<>(SB), Z29
	VBROADCASTI32X4 swapped<>(SB), Z28
	VPXORD     Z0, Z0, Z0
	XORL       AX, AX

which:
	VPMOVZXBW (SI)(AX*1), Z1
	VPSLLVW   Z1, Z30, Z1
	VPORQ     Z1, Z0, Z0
	ADDQ      $32, AX
	DECQ      CX
	JNE       which
	VEXTRACTI64X4 $1, Z0, Y1
	VPOR          Y1, Y0, Y0
	VEXTRACTI128  $1, Y0, X1
	VPOR          X1, X0, X0
	VPSHUFD       $0xee, X0, X1
	VPOR          X1, X0, X0
	VPSHUFD       $0x55, X0, X1
	VPOR          X1, X0, X0
	VMOVD         X0, R9
	MOVL          R9, AX
	SHRL          $16, AX
	ORL           AX, R9
	ANDL          $0xfffe, R9
	MOVQ          groups+32(FP), CX
	VPXORD        Z2, Z2, Z2
	VPXORD        Z16, Z16, Z16
	VPXORD        Z17, Z17, Z17
	VPXORD        Z18, Z18, Z18
	VPXORD        Z19, Z19, Z19
	VPXORD        Z20, Z20, Z20
	VPXORD        Z21, Z21, Z21
	VPXORD        Z22, Z22, Z22
	VPXORD        Z23, Z23, Z23
	VPXORD        Z24, Z24, Z24

length:
	TZCNTL       R9, AX
	BLSRL        R9, R9
	VPBROADCASTB AX, Y1
	MOVL         $16, R10
	SUBL         AX, R10
	VMOVD        R10, X3
	VPSLLW       X3, Z29, Z3
	VPBROADCASTW X2, Z2
	VPADDW       Z3, Z2, Z2
	PLACE(0, Z16)
	CMPL         CX, $1
	JEQ          placed
	PLACE(1, Z17)
	PLACE(2, Z18)
	PLACE(3, Z19)
	PLACE(4, Z20)
	PLACE(5, Z21)
	PLACE(6, Z22)
	PLACE(7, Z23)
	PLACE(8, Z24)

placed:
	TESTL R9, R9
	JNE   length
	STORE(0, Z16)
	CMPL  CX, $1
	JEQ   stored
	STORE(1, Z17)
	STORE(2, Z18)
	STORE(3, Z19)
	STORE(4, Z20)
	STORE(5, Z21)
	STORE(6, Z22)
	STORE(7, Z23)
	STORE(8, Z24)

stored:
	VZEROUPPER
	RET

// TOKEN adds the token at OFF to the bits in R8, of which there are R9.
#define TOKEN(OFF) \
	MOVWLZX OFF(SI), R10                    \
	MOVWLZX (OFF+2)(SI), R11                \
	MOVBLZX codebook_lens(BX)(R10*1), R12   \
	MOVBLZX codebook_all(BX)(R10*1), R13    \
	MOVWLZX codebook_bits(BX)(R10*2), R10   \
	SHLXL   R12, R11, R11                   \
	ORL     R11, R10                        \
	SHLXQ   R9, R10, R10                    \
	ORQ     R10, R8                         \
	ADDL    R13, R9

// func tokensBMI2(w *bitWriter, codes *codebook, tokens *token, pairs int, out unsafe.Pointer) int
TEXT ·tokensBMI2(SB), NOSPLIT, $0-48
	MOVQ w+0(FP), DX
	MOVQ codes+8(FP), BX
	MOVQ tokens+16(FP), SI
	MOVQ pairs+24(FP), CX
	MOVQ out+32(FP), DI
	MOVQ bitWriter_buf(DX), R8
	MOVQ bitWriter_n(DX), R9

pair:
	TOKEN(0)
	TOKEN(4)
	MOVQ  R8, (DI)
	MOVL  R9, AX
	SHRL  $3, AX
	ADDQ  AX, DI
	SHLL  $3, AX
	SHRXQ AX, R8, R8
	ANDL  $7, R9
	ADDQ  $8, SI
	DECQ  CX
	JNZ   pair

	MOVQ R8, bitWriter_buf(DX)
	MOVQ R9, bitWriter_n(DX)
	SUBQ out+32(FP), DI
	MOVQ DI, ret+40(FP)
	RET
