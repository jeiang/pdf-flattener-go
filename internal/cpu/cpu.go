// Package cpu tells which instructions beyond the baseline the assembly may use.
package cpu

// AVX2 is set for the level that Intel's Haswell introduced and x86-64-v3 names:
// AVX2, BMI1, BMI2, FMA, LZCNT, and MOVBE.
var AVX2 bool
