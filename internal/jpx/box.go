package jpx

import (
	"bytes"
	"math/bits"
)

// Color is what the JP2 boxes around a codestream say about its samples.
type Color struct {
	Enum     int    // enumerated color space, 0 if there is none
	ICC      []byte // or a profile
	Palette  *Palette
	Mapping  []Mapping // how channels come from components; empty for one to one
	Channels []Channel // what channels mean; empty for colors in order
}

// Palette holds the columns of a palette, one after the other.
type Palette struct {
	Entries int
	Columns []Column
}

// Column is a column of a palette: a value for each entry, with Depth bits.
type Column struct {
	Depth  int
	Signed bool
	Values []int32
}

// Mapping makes a channel from a component, through a palette column if that is not negative.
type Mapping struct{ Component, Column int }

// Kinds of channels.
const (
	ChannelColor         = 0
	ChannelOpacity       = 1
	ChannelPremultiplied = 2
)

// Channel says what channel Index means. Color is the color it belongs to,
// counted from 1, or 0 for all of them.
type Channel struct{ Index, Kind, Color int }

// Source says where the samples of a channel come from: a component, looked up in
// a palette column if there is one.
type Source struct {
	Component int
	Column    *Column
}

// Channels returns the sources of the colors in order, and that of the opacity
// channel if the image names one.
func (im *Image) Channels() (colors, opacity []Source) {
	c := &im.Color
	var all []Source
	switch {
	case c.Palette != nil && c.Mapping == nil:
		for i := range c.Palette.Columns {
			all = append(all, Source{0, &c.Palette.Columns[i]})
		}
	case c.Mapping != nil:
		for _, m := range c.Mapping {
			s := Source{Component: m.Component}
			if m.Column >= 0 && c.Palette != nil && m.Column < len(c.Palette.Columns) {
				s.Column = &c.Palette.Columns[m.Column]
			}
			if m.Component < len(im.Components) {
				all = append(all, s)
			}
		}
	}
	if all == nil {
		for i := range im.Components {
			all = append(all, Source{Component: i})
		}
	}
	all = all[:min(len(all), maxComponents)]
	if c.Channels == nil {
		return all, nil
	}
	colors = make([]Source, len(all))
	named := 0
	for _, ch := range c.Channels {
		switch {
		case ch.Index >= len(all):
		case ch.Kind == ChannelColor && ch.Color >= 1 && ch.Color <= len(all):
			colors[ch.Color-1] = all[ch.Index]
			named |= 1 << (ch.Color - 1)
		case ch.Kind == ChannelOpacity || ch.Kind == ChannelPremultiplied:
			opacity = all[ch.Index : ch.Index+1]
		}
	}
	n := bits.TrailingZeros(^uint(named))
	if n == 0 {
		return all, opacity
	}
	return colors[:n], opacity
}

// Colorants returns how many of n channels are colors, by what the image says
// about its color space.
func (im *Image) Colorants(n int) int {
	want := map[int]int{0: 1, 12: 4, 14: 3, 15: 1, 16: 3, 17: 1, 18: 3}
	if k, ok := want[im.Color.Enum]; ok && k <= n && im.Color.Enum != 0 {
		return k
	}
	if icc := im.Color.ICC; len(icc) > 20 {
		if k := map[string]int{"GRAY": 1, "RGB ": 3, "Lab ": 3, "CMYK": 4}[string(icc[16:20])]; k > 0 && k <= n {
			return k
		}
	}
	return [5]int{1, 1, 1, 3, 4}[min(n, 4)]
}

// box splits the first box off b.
func box(b []byte) (kind string, body, rest []byte, ok bool) {
	if len(b) < 8 {
		return "", nil, nil, false
	}
	size, head := be32(b), 8
	kind = string(b[4:8])
	switch {
	case size == 0:
		size = len(b)
	case size == 1:
		if len(b) < 16 || be32(b[8:]) != 0 {
			return "", nil, nil, false
		}
		size, head = be32(b[12:]), 16
	}
	if size < head {
		return "", nil, nil, false
	}
	size = min(size, len(b))
	return kind, b[head:size], b[size:], true
}

// boxes reads the boxes of a JP2 or JPX file and returns the codestream. Data that
// starts with a codestream is returned as it is.
func (c *Color) boxes(b []byte) []byte {
	if len(b) >= 4 && be32(b) == markSOC<<16|markSIZ {
		return b
	}
	code := []byte(nil)
	for rest := b; ; {
		kind, body, next, ok := box(rest)
		if !ok {
			break
		}
		rest = next
		switch kind {
		case "jp2h":
			c.header(body)
		case "jp2c":
			if code == nil {
				code = body
			}
		}
	}
	if len(code) < 4 || be32(code) != markSOC<<16|markSIZ {
		if i := bytes.Index(b, []byte{0xff, 0x4f, 0xff, 0x51}); i >= 0 {
			return b[i:]
		}
	}
	return code
}

func (c *Color) header(b []byte) {
	best := -1 << 10
	for {
		kind, body, rest, ok := box(b)
		if !ok {
			return
		}
		b = rest
		switch kind {
		case "colr":
			if len(body) < 3 {
				continue
			}
			rank := int(int8(body[1]))
			if rank <= best {
				continue
			}
			switch method := body[0]; {
			case method == 1 && len(body) >= 7:
				c.Enum, c.ICC, best = be32(body[3:]), nil, rank
			case (method == 2 || method == 3) && len(body) > 3+128:
				c.Enum, c.ICC, best = 0, body[3:], rank
			}
		case "pclr":
			c.palette(body)
		case "cmap":
			c.Mapping = nil
			for ; len(body) >= 4; body = body[4:] {
				m := Mapping{be16(body), -1}
				if body[2] == 1 {
					m.Column = int(body[3])
				}
				c.Mapping = append(c.Mapping, m)
			}
		case "cdef":
			if len(body) < 2 {
				continue
			}
			c.Channels = nil
			n := be16(body)
			for body = body[2:]; n > 0 && len(body) >= 6; body = body[6:] {
				c.Channels = append(c.Channels, Channel{be16(body), be16(body[2:]), be16(body[4:])})
				n--
			}
		}
	}
}

func (c *Color) palette(b []byte) {
	if len(b) < 3 {
		return
	}
	p := &Palette{Entries: be16(b)}
	n := int(b[2])
	b = b[3:]
	if len(b) < n || p.Entries == 0 || p.Entries > 1024 {
		return
	}
	size := 0
	for _, d := range b[:n] {
		col := Column{Depth: int(d&0x7f) + 1, Signed: d&0x80 != 0}
		if col.Depth > 32 {
			return
		}
		size += (col.Depth + 7) / 8
		p.Columns = append(p.Columns, col)
	}
	b = b[n:]
	if len(b) < size*p.Entries {
		return
	}
	for range p.Entries {
		for k := range p.Columns {
			col := &p.Columns[k]
			v := uint32(0)
			for range (col.Depth + 7) / 8 {
				v = v<<8 | uint32(b[0])
				b = b[1:]
			}
			col.Values = append(col.Values, int32(v))
		}
	}
	c.Palette = p
}
