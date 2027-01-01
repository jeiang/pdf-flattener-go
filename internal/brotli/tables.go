package brotli

import _ "embed"

// dictionary holds the words of RFC 7932 appendix A, by length. It equals c/common/dictionary.bin of
// google/brotli, and the LICENSE in this directory is for it alone.
//
//go:embed dictionary.bin
var dictionary string

// wordBits is the logarithm of the number of words of each length.
var wordBits = [25]uint8{4: 10, 10, 11, 11, 10, 10, 10, 10, 10, 9, 9, 8, 7, 7, 8, 7, 7, 6, 6, 5, 5}

// wordStart is where the words of each length start.
var wordStart [25]int

// Kinds of transforms, as appendix B numbers them.
const (
	whole      = 0
	upperFirst = 1
	upperAll   = 2
	dropFirst  = 2  // plus the number of bytes
	dropLast   = 11 // plus the number of bytes
)

// transforms are the forms words come in, of appendix B.
var transforms = [121]struct {
	prefix string
	kind   uint8
	suffix string
}{
	{"", whole, ""},
	{"", whole, " "},
	{" ", whole, " "},
	{"", dropFirst + 1, ""},
	{"", upperFirst, " "},
	{"", whole, " the "},
	{" ", whole, ""},
	{"s ", whole, " "},
	{"", whole, " of "},
	{"", upperFirst, ""},
	{"", whole, " and "},
	{"", dropFirst + 2, ""},
	{"", dropLast + 1, ""},
	{", ", whole, " "},
	{"", whole, ", "},
	{" ", upperFirst, " "},
	{"", whole, " in "},
	{"", whole, " to "},
	{"e ", whole, " "},
	{"", whole, "\""},
	{"", whole, "."},
	{"", whole, "\">"},
	{"", whole, "\n"},
	{"", dropLast + 3, ""},
	{"", whole, "]"},
	{"", whole, " for "},
	{"", dropFirst + 3, ""},
	{"", dropLast + 2, ""},
	{"", whole, " a "},
	{"", whole, " that "},
	{" ", upperFirst, ""},
	{"", whole, ". "},
	{".", whole, ""},
	{" ", whole, ", "},
	{"", dropFirst + 4, ""},
	{"", whole, " with "},
	{"", whole, "'"},
	{"", whole, " from "},
	{"", whole, " by "},
	{"", dropFirst + 5, ""},
	{"", dropFirst + 6, ""},
	{" the ", whole, ""},
	{"", dropLast + 4, ""},
	{"", whole, ". The "},
	{"", upperAll, ""},
	{"", whole, " on "},
	{"", whole, " as "},
	{"", whole, " is "},
	{"", dropLast + 7, ""},
	{"", dropLast + 1, "ing "},
	{"", whole, "\n\t"},
	{"", whole, ":"},
	{" ", whole, ". "},
	{"", whole, "ed "},
	{"", dropFirst + 9, ""},
	{"", dropFirst + 7, ""},
	{"", dropLast + 6, ""},
	{"", whole, "("},
	{"", upperFirst, ", "},
	{"", dropLast + 8, ""},
	{"", whole, " at "},
	{"", whole, "ly "},
	{" the ", whole, " of "},
	{"", dropLast + 5, ""},
	{"", dropLast + 9, ""},
	{" ", upperFirst, ", "},
	{"", upperFirst, "\""},
	{".", whole, "("},
	{"", upperAll, " "},
	{"", upperFirst, "\">"},
	{"", whole, "=\""},
	{" ", whole, "."},
	{".com/", whole, ""},
	{" the ", whole, " of the "},
	{"", upperFirst, "'"},
	{"", whole, ". This "},
	{"", whole, ","},
	{".", whole, " "},
	{"", upperFirst, "("},
	{"", upperFirst, "."},
	{"", whole, " not "},
	{" ", whole, "=\""},
	{"", whole, "er "},
	{" ", upperAll, " "},
	{"", whole, "al "},
	{" ", upperAll, ""},
	{"", whole, "='"},
	{"", upperAll, "\""},
	{"", upperFirst, ". "},
	{" ", whole, "("},
	{"", whole, "ful "},
	{" ", upperFirst, ". "},
	{"", whole, "ive "},
	{"", whole, "less "},
	{"", upperAll, "'"},
	{"", whole, "est "},
	{" ", upperFirst, "."},
	{"", upperAll, "\">"},
	{" ", whole, "='"},
	{"", upperFirst, ","},
	{"", whole, "ize "},
	{"", upperAll, "."},
	{"\xc2\xa0", whole, ""},
	{" ", whole, ","},
	{"", upperFirst, "=\""},
	{"", upperAll, "=\""},
	{"", whole, "ous "},
	{"", upperAll, ", "},
	{"", upperFirst, "='"},
	{" ", upperFirst, ","},
	{" ", upperAll, "=\""},
	{" ", upperAll, ", "},
	{"", upperAll, ","},
	{"", upperAll, "("},
	{"", upperAll, ". "},
	{" ", upperAll, "."},
	{"", upperAll, "='"},
	{" ", upperAll, ". "},
	{" ", upperFirst, "=\""},
	{" ", upperAll, "='"},
	{" ", upperFirst, "='"},
}

// contexts gives the parts of a literal's context that its last two neighbours
// make up in each context mode: the last one's, then the one's before.
var contexts [4][512]uint8

var utf8Last = [256]uint8{
	0, 0, 0, 0, 0, 0, 0, 0, 0, 4, 4, 0, 0, 4, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	8, 12, 16, 12, 12, 20, 12, 16, 24, 28, 12, 12, 32, 12, 36, 12, 44, 44, 44, 44, 44, 44, 44, 44, 44, 44, 32, 32, 24, 40, 28, 12,
	12, 48, 52, 52, 52, 48, 52, 52, 52, 48, 52, 52, 52, 52, 52, 48, 52, 52, 52, 52, 52, 48, 52, 52, 52, 52, 52, 24, 12, 28, 12, 12,
	12, 56, 60, 60, 60, 56, 60, 60, 60, 56, 60, 60, 60, 60, 60, 56, 60, 60, 60, 60, 60, 56, 60, 60, 60, 60, 60, 24, 12, 28, 12, 0,
	0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1,
	0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1,
	2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3,
	2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3,
}

var utf8Before = [256]uint8{
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 1, 1, 1, 1, 1, 1,
	1, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 1, 1, 1, 1, 1,
	1, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 1, 1, 1, 1, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2,
}

// signed sorts bytes by magnitude and sign.
var signed = [256]uint8{
	0, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2,
	2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2,
	3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3,
	3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3,
	4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4,
	4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4,
	5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5,
	5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 7,
}

// command is the meaning of an insert-and-copy symbol.
type command struct {
	insert, copied         uint16
	insertBits, copiedBits uint8
	context                uint8 // of its distance
	again                  bool  // the last distance is meant
}

var (
	commands   [704]command
	countStart [26]int
	countBits  = [26]uint8{2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 6, 6, 7, 8, 9, 10, 11, 12, 13, 24}
)

func init() {
	for n := 4; n < 24; n++ {
		wordStart[n+1] = wordStart[n] + n<<wordBits[n]
	}
	for i := range 256 {
		contexts[0][i] = uint8(i & 63)
		contexts[1][i] = uint8(i >> 2)
		contexts[2][i], contexts[2][256+i] = utf8Last[i], utf8Before[i]
		contexts[3][i], contexts[3][256+i] = signed[i]<<3, signed[i]
	}
	countStart[0] = 1
	for i := range 25 {
		countStart[i+1] = countStart[i] + 1<<countBits[i]
	}

	insertBits := [24]uint8{6: 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 7, 8, 9, 10, 12, 14, 24}
	copiedBits := [24]uint8{8: 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 7, 8, 9, 10, 24}
	var insert, copied [24]uint16
	copied[0] = 2
	for i := range 23 {
		insert[i+1] = insert[i] + 1<<insertBits[i]
		copied[i+1] = copied[i] + 1<<copiedBits[i]
	}
	// The first codes of each block of 64 symbols.
	cells := [11][2]int{{0, 0}, {0, 8}, {0, 0}, {0, 8}, {8, 0}, {8, 8}, {0, 16}, {16, 0}, {8, 16}, {16, 8}, {16, 16}}
	for i := range commands {
		cell := cells[i>>6]
		a, b := cell[0]+i>>3&7, cell[1]+i&7
		commands[i] = command{
			insert: insert[a], insertBits: insertBits[a],
			copied: copied[b], copiedBits: copiedBits[b],
			context: uint8(min(b, 3)), again: i < 128,
		}
	}
}
