package flatten

import "encoding/binary"

func le64(b []byte, i int) uint64 { return binary.LittleEndian.Uint64(b[i:]) }
