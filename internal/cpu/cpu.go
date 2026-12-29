// Package cpu tells which instructions beyond the baseline the assembly may use.
package cpu

// AVX2 is set for the level that Intel's Haswell introduced and x86-64-v3 names:
// AVX2, BMI1, BMI2, FMA, LZCNT, and MOVBE.
var AVX2 bool

// AVX512 is set for what Intel's Ice Lake and AMD's Zen 4 introduced: AVX2, the subsets F,
// BW, CD, DQ, VL, VBMI, VBMI2, BITALG, and VPOPCNTDQ of AVX-512, and GFNI.
var AVX512 bool

// AES is set for AVX2 with the instructions for AES, and VAES if those take vectors, too.
var AES, VAES bool
