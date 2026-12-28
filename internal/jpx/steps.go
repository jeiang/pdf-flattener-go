package jpx

import (
	"math"
	"math/bits"
)

// Steps tells how coarsely the image is quantized. For each component that Decode
// delivers in the given form, it returns the steps for the coefficients of an 8x8
// DCT, row by row, that would lose as much at each frequency as the image already
// has. They are infinite where nothing is left. If the image lost nothing at all,
// exact is true instead. A few tiles speak for the others.
func (im *Image) Steps(form Form) (steps [][64]float64, exact bool) {
	const some = 9
	cs := im.cs
	sums := make([][64]weighted, len(cs.comps))
	exact = true
	scale := 1.0
	n := min(some, len(cs.tiles))
	for i := range n {
		at := (2*i + 1) * len(cs.tiles) / (2 * n)
		t, err := cs.read(at)
		if err != nil {
			continue
		}
		cs.tiles[at].read = t
		for c := range t.comps {
			if !t.comps[c].addSteps(t, cs.comps[c].Depth, &sums[c]) {
				exact = false
			}
		}
		if form == Luma {
			// Without the transform, or with the reversible one, luma and chroma are
			// weighted sums, in which errors shrink.
			if c := &t.comps[0]; !c.mixed || c.reversible {
				scale = 0.6
			}
		}
	}
	if exact {
		return nil, true
	}
	steps = make([][64]float64, len(sums))
	for c := range sums {
		for k, w := range sums[c] {
			steps[c][k] = math.Inf(1)
			if w.weight > 0 {
				steps[c][k] = scale * math.Exp2(w.sum/w.weight)
			}
		}
	}
	return steps, false
}

type weighted struct{ sum, weight float64 }

func (w *weighted) add(v, weight float64) { w.sum, w.weight = w.sum+v*weight, w.weight+weight }

// gains53 has the lengths of the basis vectors of the inverse 5-3 transform, by
// level and number of high-pass directions. They double with every further level.
var gains53 = [5][3]float64{{1.5, 1.038, .7186}, {2.75, 1.592, .9218}, {5.375, 2.919, 1.586}, {10.68, 5.703, 3.043}, {21.34, 11.33, 6.019}}

// addSteps adds the binary logarithm of the steps of one component to sums,
// weighted by how much data there is. It returns false if anything was lost.
func (c *tileComp) addSteps(t *tile, depth int, sums *[64]weighted) (exact bool) {
	exact = c.reversible
	for r := range c.res {
		res := &c.res[r]
		level := c.levels
		if r > 0 {
			level += 1 - r
		}
		for n := range res.bands {
			b := &res.bands[n]
			var left weighted // bit planes that were cut off
			for k := range res.precincts {
				g := &res.precincts[k].grids[n]
				for _, q := range t.blocks[g.blocks:][:g.nx*g.ny] {
					if !q.included {
						continue
					}
					size := 0
					for at := q.first; at >= 0; at = t.pieces[at].next {
						size += int(t.pieces[at].size)
					}
					cut := 3*(b.planes+c.roi-int(q.missing)) - int(q.passes) - 2
					exact = exact && cut <= 0
					left.add(float64(max(0, cut))/3, float64(size))
				}
			}
			if left.weight == 0 {
				continue
			}
			step := left.sum/left.weight + float64(8-depth)
			switch high := bits.OnesCount8(b.orient); {
			case !c.reversible:
				step += math.Log2(1.04*b.nominal) + float64(level) // the basis vectors of the 9-7 transform are this long, nearly
			case level > 0:
				step += math.Log2(gains53[min(level, 5)-1][high]) + float64(max(0, level-5))
			}
			for k := range sums {
				l, orient := subband(k&7, k>>3)
				if l == level && orient == b.orient || l == deepest && level >= deepest || r == 0 && l > level {
					sums[k].add(step, left.weight)
				}
			}
		}
	}
	return exact
}

const deepest = 4

// subband returns the level and orientation of the sub-band that has the frequency
// (u, v) of an 8x8 DCT. Level deepest stands for all below it.
func subband(u, v int) (level int, orient uint8) {
	levels := [8]int{deepest, 3, 2, 2, 1, 1, 1, 1}
	level = min(levels[u], levels[v])
	if level < deepest && levels[u] == level {
		orient |= 1
	}
	if level < deepest && levels[v] == level {
		orient |= 2
	}
	return level, orient
}
