//go:build !amd64 || purego

package jpx

func lift53EvenWide(dst, a, b []int32) int              { return 0 }
func lift53OddWide(dst, a, b []int32) int               { return 0 }
func lift53Wide(a, b, c, d []int32) int                 { return 0 }
func lift97StepWide(dst, a, b []float32, f float32) int { return 0 }
func lift97Wide(r0, r1, r2, r3, r4, r5 []float32) int   { return 0 }

func lift97TwiceWide(r0, r1, r2, r3, r4, r5, r6, r7 []float32) bool { return false }

func across53Wide(dst, lo, hi []int32, odd int) bool      { return false }
func across97Wide(dst, lo, hi []float32, odd int) bool    { return false }
func scaleIntsWide(p []int32, scale float32) int          { return 0 }
func gatherWide([]int32, []int16, []cell, int, bool) bool { return false }
func scaleFloatsWide(p []float32, scale float32) int      { return 0 }
func mixFloatsWide(r, g, b []float32) int                 { return 0 }
func unmixIntsWide(y, u, v []int32) int                   { return 0 }
func unmixFloatsWide(y, cb, cr []float32) int             { return 0 }
func clipIntsWide(p []int32, half, top int32) int         { return 0 }
func clipFloatsWide(p []float32, half, top float32) int   { return 0 }
