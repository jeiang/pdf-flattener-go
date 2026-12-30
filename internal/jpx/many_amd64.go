//go:build !purego

package jpx

import (
	"math"
	"math/bits"
	"slices"
	"unsafe"

	"github.com/jeiang/pdf-flattener-go/internal/cpu"
)

const (
	laneSlots = 64 // code-blocks that are decoded at the same time
	fewJobs   = 6  // which take no longer one after the other
)

// useLanes says whether there is code that decodes many code-blocks at the same time.
func useLanes() bool { return cpu.AVX512 }

// manyBlocks decodes code-blocks side by side: a pass of each before the next one of any.
type manyBlocks struct {
	lanes  *lanes
	blocks []laneBlock
	data   [laneSlots][]byte
	jobs   [laneSlots]*job
	left   [laneSlots]int // passes
	active []*laneBlock
	slots  []int32 // of those
	free   []int32 // slots
	list   [laneSlots]*laneBlock
	queue  []*job
}

func (m *manyBlocks) reset() {
	if m.lanes == nil {
		b := make([]byte, (laneSlots+1)*unsafe.Sizeof(laneBlock{}))
		m.blocks = unsafe.Slice((*laneBlock)(unsafe.Pointer(&b[-uintptr(unsafe.Pointer(&b[0]))&63])), laneSlots)
		m.lanes = newLanes()
	}
	m.active, m.slots, m.free = m.active[:0], m.slots[:0], m.free[:0]
	for i := range int32(laneSlots) {
		m.free = append(m.free, laneSlots-1-i)
	}
}

// lanePasses returns how many passes the assembly code has to do for a job, or none if it
// cannot do them all.
func (j *job) lanePasses() int {
	n := min(j.passes, 3*j.planes-2)
	if j.passes == 0 || j.w > 64 || j.h > 64 || j.style != 0 || j.roi != 0 || n > 3*(lanePlanes-1)-2 {
		return 0
	}
	return n
}

// decode does those of the jobs that the assembly code can, unless they are few.
func (m *manyBlocks) decode(jobs []job) {
	// Those with the most passes come first, for the last ones to end at about the same time.
	var places [3 * lanePlanes]int
	for i := range jobs {
		places[jobs[i].lanePasses()]++
	}
	n := 0
	for p := len(places) - 1; p > 0; p-- {
		places[p], n = n, n+places[p]
	}
	if n < fewJobs {
		return
	}
	m.reset()
	m.queue = slices.Grow(m.queue[:0], n)[:n]
	for i := range jobs {
		if p := jobs[i].lanePasses(); p > 0 {
			m.queue[places[p]] = &jobs[i]
			places[p]++
		}
	}
	for left := m.queue; ; {
		for len(m.free) > 0 && len(left) > 0 {
			m.start(left[0])
			left = left[1:]
		}
		if len(m.active) == 0 {
			break
		}
		if list := m.sorted(1); len(list) > 0 {
			m.lanes.cleanup(list)
		}
		if m.finish(false); len(m.active) == 0 {
			continue
		}
		beforeSignificance(m.lanes, &m.active[0], len(m.active))
		if list := m.sorted(1); len(list) > 0 {
			m.lanes.significance(list)
		}
		if m.finish(true); len(m.active) == 0 {
			continue
		}
		afterSignificance(m.lanes, &m.active[0], len(m.active))
		if list := m.sorted(0); len(list) > 0 {
			m.lanes.refinement(list)
		}
		m.finish(false)
	}
	clear(m.queue)
}

// sorted returns the active blocks with something to do, from the most to the least except
// for small differences.
func (m *manyBlocks) sorted(k int) []*laneBlock {
	most := uint32(0)
	for _, b := range m.active {
		most = max(most, b.weight[k])
	}
	shift := max(7, bits.Len32(most)) - 7
	var places [1 << 7]uint8
	for _, b := range m.active {
		if w := b.weight[k]; w != 0 {
			places[^(w>>shift)%uint32(len(places))]++
		}
	}
	n := uint8(0)
	for i, count := range places {
		places[i], n = n, n+count
	}
	for _, b := range m.active {
		if w := b.weight[k]; w != 0 {
			place := &places[^(w>>shift)%uint32(len(places))]
			m.list[*place%laneSlots] = b
			*place++
		}
	}
	return m.list[:n]
}

func (m *manyBlocks) start(j *job) {
	slot := m.free[len(m.free)-1]
	m.free = m.free[:len(m.free)-1]
	b := &m.blocks[slot]
	m.data[slot], _, _ = j.t.segment(m.data[slot][:0], j.first, math.MaxInt)
	b.begin(j.orient, m.data[slot])
	passes := j.lanePasses()
	m.jobs[slot], m.left[slot] = j, passes
	stripes, planes := (j.h+3)>>2, (passes+4)/3
	b.stripes, b.plane = uint32(stripes), uint32(lanePlanes-1-planes)
	b.todo, b.open, b.again = [16]uint8{}, [16]uint8{}, [16]uint8{}
	clear(b.sig[:stripes+2])
	clear(b.neg[:stripes+2])
	for u := range 8 {
		b.valid[0][u] = uint64(validIn(j.w, j.h, stripes-1, u))
		b.valid[1][u] = uint64(validIn(j.w, 4, 0, u))
	}
	unused := b.plane
	from := uint32(lanePlanes / 2)
	if unused < from {
		from = 0
	}
	for s := range stripes {
		v, runs := &b.valid[1], uint8(1<<(j.w>>3)-1)
		if s == stripes-1 {
			v = &b.valid[0]
			if j.h&3 != 0 {
				runs = 0
			}
		}
		for u := range 8 {
			b.units[s][u] = laneUnit{uint32(v[u]), uint32(v[u])}
		}
		b.older[s] = [8]laneOlder{}
		if from < unused {
			clear(b.planes[s][from:unused])
		}
		b.todo[s], b.open[s] = uint8(1<<((j.w+7)>>3)-1), runs
	}
	b.open[7] &= 0x7f
	b.open[15] &= 0x7f
	b.weight[1] = uint32(j.w*j.h/4 + 1)
	m.active = append(m.active, b)
	m.slots = append(m.slots, slot)
}

// finish counts a pass of the active blocks and writes those that have no other. With
// half, it was a significance pass.
func (m *manyBlocks) finish(half bool) {
	n := 0
	for i, slot := range m.slots {
		b := m.active[i]
		if m.left[slot]--; m.left[slot] > 0 {
			m.active[n], m.slots[n] = b, slot
			n++
			continue
		}
		j := m.jobs[slot]
		m.write(b, j, half)
		j.done()
		m.jobs[slot] = nil
		m.free = append(m.free, slot)
	}
	m.active, m.slots = m.active[:n], m.slots[:n]
}

func (m *manyBlocks) write(b *laneBlock, j *job, half bool) {
	planes := (j.lanePasses() + 4) / 3
	columns, rows := j.w, int(4*b.stripes)
	if j.wide {
		columns = (columns + 15) &^ 15
	}
	var last, deep uint64
	if half {
		last = math.MaxUint64
	}
	if planes+1 > lanePlanes/2 {
		deep = 1
	}
	if j.words != nil {
		_ = j.words[(rows-1)*j.stride+columns-1]
		shift := 1 // for all bits to stay
		if j.reversible {
			shift = j.below
		}
		laneWords(m.lanes, b, &j.words[0], j.stride, columns, last, deep, uint64(shift))
		return
	}
	_ = j.dst[(rows-1)*j.stride+columns-1]
	if j.reversible {
		laneInts(m.lanes, b, &j.dst[0], j.stride, columns, last, deep, uint64(j.below))
	} else {
		laneFloats(m.lanes, b, &j.dst[0], j.stride, columns, last, deep, j.step*0.5*float32(uint64(1)<<j.below))
	}
}

// peek returns the 64 bits, or at least 57, from the given one on.
func peek(data []byte, at int) uint64 {
	return bits.ReverseBytes64(*(*uint64)(unsafe.Pointer((*[8]byte)(data[at>>3:])))) << (at & 7)
}
