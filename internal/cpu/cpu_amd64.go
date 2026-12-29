//go:build !purego

package cpu

func cpuid(leaf, sub uint32) (a, b, c, d uint32)

func xgetbv() uint32

func init() {
	top, _, _, _ := cpuid(0, 0)
	if top < 7 {
		return
	}
	_, _, c1, _ := cpuid(1, 0)
	const osxsave, avx, fma, movbe = 1 << 27, 1 << 28, 1 << 12, 1 << 22
	if c1&osxsave == 0 || c1&avx == 0 || xgetbv()&6 != 6 {
		return
	}
	_, b7, c7, _ := cpuid(7, 0)
	_, _, cx, _ := cpuid(0x80000001, 0)
	const bmi1, avx2, bmi2, lzcnt = 1 << 3, 1 << 5, 1 << 8, 1 << 5
	AVX2 = b7&(bmi1|avx2|bmi2) == bmi1|avx2|bmi2 && c1&(fma|movbe) == fma|movbe && cx&lzcnt != 0
	const aes, vaes = 1 << 25, 1 << 9
	AES = AVX2 && c1&aes != 0
	VAES = AES && c7&vaes != 0
	const (
		in7b = 1<<16 | 1<<17 | 1<<28 | 1<<30 | 1<<31 // F, DQ, CD, BW, VL
		in7c = 1<<1 | 1<<6 | 1<<8 | 1<<12 | 1<<14    // VBMI, VBMI2, GFNI, BITALG, VPOPCNTDQ
	)
	AVX512 = AVX2 && xgetbv()&0xe6 == 0xe6 && b7&in7b == in7b && c7&in7c == in7c
}
