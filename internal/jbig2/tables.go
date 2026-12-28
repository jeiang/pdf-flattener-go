package jbig2

// standard holds tables B.1 to B.15. Entry 0 is unused.
var standard = func() (t [16]*huffman) {
	for i, lines := range standardLines {
		if len(lines) > 0 {
			t[i] = newHuffman(lines)
		}
	}
	return
}()

var standardLines = [16][]line{
	1: {
		{0, 1, 4, normal}, {16, 2, 8, normal}, {272, 3, 16, normal}, {65808, 3, 32, normal},
	},
	2: {
		{0, 1, 0, normal}, {1, 2, 0, normal}, {2, 3, 0, normal}, {3, 4, 3, normal}, {11, 5, 6, normal},
		{75, 6, 32, normal}, {0, 6, 0, outOfBand},
	},
	3: {
		{-256, 8, 8, normal}, {0, 1, 0, normal}, {1, 2, 0, normal}, {2, 3, 0, normal}, {3, 4, 3, normal},
		{11, 5, 6, normal}, {-257, 8, 32, lower}, {75, 7, 32, normal}, {0, 6, 0, outOfBand},
	},
	4: {
		{1, 1, 0, normal}, {2, 2, 0, normal}, {3, 3, 0, normal}, {4, 4, 3, normal}, {12, 5, 6, normal},
		{76, 5, 32, normal},
	},
	5: {
		{-255, 7, 8, normal}, {1, 1, 0, normal}, {2, 2, 0, normal}, {3, 3, 0, normal}, {4, 4, 3, normal},
		{12, 5, 6, normal}, {-256, 7, 32, lower}, {76, 6, 32, normal},
	},
	6: {
		{-2048, 5, 10, normal}, {-1024, 4, 9, normal}, {-512, 4, 8, normal}, {-256, 4, 7, normal},
		{-128, 5, 6, normal}, {-64, 5, 5, normal}, {-32, 4, 5, normal}, {0, 2, 7, normal},
		{128, 3, 7, normal}, {256, 3, 8, normal}, {512, 4, 9, normal}, {1024, 4, 10, normal},
		{-2049, 6, 32, lower}, {2048, 6, 32, normal},
	},
	7: {
		{-1024, 4, 9, normal}, {-512, 3, 8, normal}, {-256, 4, 7, normal}, {-128, 5, 6, normal},
		{-64, 5, 5, normal}, {-32, 4, 5, normal}, {0, 4, 5, normal}, {32, 5, 5, normal},
		{64, 5, 6, normal}, {128, 4, 7, normal}, {256, 3, 8, normal}, {512, 3, 9, normal},
		{1024, 3, 10, normal}, {-1025, 5, 32, lower}, {2048, 5, 32, normal},
	},
	8: {
		{-15, 8, 3, normal}, {-7, 9, 1, normal}, {-5, 8, 1, normal}, {-3, 9, 0, normal},
		{-2, 7, 0, normal}, {-1, 4, 0, normal}, {0, 2, 1, normal}, {2, 5, 0, normal}, {3, 6, 0, normal},
		{4, 3, 4, normal}, {20, 6, 1, normal}, {22, 4, 4, normal}, {38, 4, 5, normal}, {70, 5, 6, normal},
		{134, 5, 7, normal}, {262, 6, 7, normal}, {390, 7, 8, normal}, {646, 6, 10, normal},
		{-16, 9, 32, lower}, {1670, 9, 32, normal}, {0, 2, 0, outOfBand},
	},
	9: {
		{-31, 8, 4, normal}, {-15, 9, 2, normal}, {-11, 8, 2, normal}, {-7, 9, 1, normal},
		{-5, 7, 1, normal}, {-3, 4, 1, normal}, {-1, 3, 1, normal}, {1, 3, 1, normal}, {3, 5, 1, normal},
		{5, 6, 1, normal}, {7, 3, 5, normal}, {39, 6, 2, normal}, {43, 4, 5, normal}, {75, 4, 6, normal},
		{139, 5, 7, normal}, {267, 5, 8, normal}, {523, 6, 8, normal}, {779, 7, 9, normal},
		{1291, 6, 11, normal}, {-32, 9, 32, lower}, {3339, 9, 32, normal}, {0, 2, 0, outOfBand},
	},
	10: {
		{-21, 7, 4, normal}, {-5, 8, 0, normal}, {-4, 7, 0, normal}, {-3, 5, 0, normal},
		{-2, 2, 2, normal}, {2, 5, 0, normal}, {3, 6, 0, normal}, {4, 7, 0, normal}, {5, 8, 0, normal},
		{6, 2, 6, normal}, {70, 5, 5, normal}, {102, 6, 5, normal}, {134, 6, 6, normal},
		{198, 6, 7, normal}, {326, 6, 8, normal}, {582, 6, 9, normal}, {1094, 6, 10, normal},
		{2118, 7, 11, normal}, {-22, 8, 32, lower}, {4166, 8, 32, normal}, {0, 2, 0, outOfBand},
	},
	11: {
		{1, 1, 0, normal}, {2, 2, 1, normal}, {4, 4, 0, normal}, {5, 4, 1, normal}, {7, 5, 1, normal},
		{9, 5, 2, normal}, {13, 6, 2, normal}, {17, 7, 2, normal}, {21, 7, 3, normal}, {29, 7, 4, normal},
		{45, 7, 5, normal}, {77, 7, 6, normal}, {141, 7, 32, normal},
	},
	12: {
		{1, 1, 0, normal}, {2, 2, 0, normal}, {3, 3, 1, normal}, {5, 5, 0, normal}, {6, 5, 1, normal},
		{8, 6, 1, normal}, {10, 7, 0, normal}, {11, 7, 1, normal}, {13, 7, 2, normal}, {17, 7, 3, normal},
		{25, 7, 4, normal}, {41, 8, 5, normal}, {73, 8, 32, normal},
	},
	13: {
		{1, 1, 0, normal}, {2, 3, 0, normal}, {3, 4, 0, normal}, {4, 5, 0, normal}, {5, 4, 1, normal},
		{7, 3, 3, normal}, {15, 6, 1, normal}, {17, 6, 2, normal}, {21, 6, 3, normal}, {29, 6, 4, normal},
		{45, 6, 5, normal}, {77, 7, 6, normal}, {141, 7, 32, normal},
	},
	14: {
		{-2, 3, 0, normal}, {-1, 3, 0, normal}, {0, 1, 0, normal}, {1, 3, 0, normal}, {2, 3, 0, normal},
	},
	15: {
		{-24, 7, 4, normal}, {-8, 6, 2, normal}, {-4, 5, 1, normal}, {-2, 4, 0, normal},
		{-1, 3, 0, normal}, {0, 1, 0, normal}, {1, 3, 0, normal}, {2, 4, 0, normal}, {3, 5, 1, normal},
		{5, 6, 2, normal}, {9, 7, 4, normal}, {-25, 7, 32, lower}, {25, 7, 32, normal},
	},
}
