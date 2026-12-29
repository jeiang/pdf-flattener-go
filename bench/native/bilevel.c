// Decodes the images of a pack that bench/bilevel wrote with libtiff or jbig2dec.
//   bilevel ccitt|jbig2 PACK RUNS
// Prints the time of the best run in ms and how many pixels are black.
//   cc -O3 bilevel.c -ltiff -ljbig2dec -o bilevel
#include <stddef.h>
#include <stdint.h>

#include <jbig2.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <tiffio.h>
#include <time.h>

typedef struct { uint8_t *p; size_t n, at; } mem;

static tmsize_t rd(thandle_t h, void *b, tmsize_t n) {
	mem *m = h;
	if ((size_t)n > m->n - m->at) n = m->n - m->at;
	memcpy(b, m->p + m->at, n);
	m->at += n;
	return n;
}
static tmsize_t wr(thandle_t h, void *b, tmsize_t n) { return 0; }
static toff_t seek(thandle_t h, toff_t at, int from) {
	mem *m = h;
	if (from == SEEK_CUR) at += m->at;
	if (from == SEEK_END) at += m->n;
	return m->at = at < m->n ? at : m->n;
}
static int done(thandle_t h) { return 0; }
static toff_t size(thandle_t h) { return ((mem *)h)->n; }
static void quiet(void *d, const char *m, Jbig2Severity s, uint32_t n) {}

static uint8_t *entry(uint8_t *p, uint16_t tag, uint32_t value) {
	uint16_t head[2] = {tag, 4};
	uint32_t rest[2] = {1, value};
	memcpy(p, head, 4);
	memcpy(p + 4, rest, 8);
	return p + 12;
}

static uint8_t *file, *pixels;

// tiff wraps Group 4 data in a file in memory and has libtiff decode it.
static uint8_t *tiff(uint32_t w, uint32_t h, uint8_t *data, uint32_t n) {
	uint32_t dir = (8 + n + 1) & ~1u;
	uint16_t count = 9;
	memcpy(file, "II*\0", 4);
	memcpy(file + 4, &dir, 4);
	memcpy(file + 8, data, n);
	memcpy(file + dir, &count, 2);
	uint8_t *p = file + dir + 2;
	p = entry(p, 256, w);
	p = entry(p, 257, h);
	p = entry(p, 258, 1);
	p = entry(p, 259, 4);
	p = entry(p, 262, 0);
	p = entry(p, 273, 8);
	p = entry(p, 277, 1);
	p = entry(p, 278, h);
	p = entry(p, 279, n);
	memset(p, 0, 4);
	mem m = {file, p + 4 - file, 0};
	TIFF *t = TIFFClientOpen("pack", "rm", &m, rd, wr, seek, done, size, 0, 0);
	if (!t) return 0;
	TIFFReadEncodedStrip(t, 0, pixels, -1);
	TIFFClose(t);
	return pixels;
}

static long black(const uint8_t *p, size_t stride, uint32_t w, uint32_t h) {
	long n = 0;
	for (uint32_t y = 0; y < h; y++, p += stride) {
		for (uint32_t i = 0; i < w / 8; i++) n += __builtin_popcount(p[i]);
		if (w % 8) n += __builtin_popcount(p[w / 8] >> (8 - w % 8));
	}
	return n;
}

int main(int argc, char **argv) {
	FILE *f = fopen(argv[2], "rb");
	if (!f) return 1;
	fseek(f, 0, SEEK_END);
	size_t n = ftell(f);
	rewind(f);
	uint8_t *pack = malloc(n);
	if (fread(pack, 1, n, f) != n) return 1;
	fclose(f);
	int isTiff = !strcmp(argv[1], "ccitt"), runs = atoi(argv[3]);
	TIFFSetErrorHandler(0);
	TIFFSetWarningHandler(0);
	size_t most = 0, longest = 0;
	uint32_t head[4];
	for (uint8_t *p = pack; p < pack + n; p += 16 + head[2] + head[3]) {
		memcpy(head, p, 16);
		size_t raw = (head[0] + 7) / 8 * (size_t)head[1];
		if (raw > most) most = raw;
		if (head[3] > longest) longest = head[3];
	}
	file = malloc(longest + 200);
	pixels = malloc(most);
	double best = 1e18;
	long sum = 0;
	for (int run = 0; run < runs; run++) {
		struct timespec a, b;
		clock_gettime(CLOCK_MONOTONIC, &a);
		for (uint8_t *p = pack; p < pack + n; p += 16 + head[2] + head[3]) {
			memcpy(head, p, 16);
			uint8_t *data = p + 16;
			if (isTiff) {
				uint8_t *im = tiff(head[0], head[1], data, head[3]);
				if (im && !run) sum += black(im, (head[0] + 7) / 8, head[0], head[1]);
				continue;
			}
			Jbig2GlobalCtx *globals = 0;
			if (head[2]) {
				Jbig2Ctx *g = jbig2_ctx_new(0, JBIG2_OPTIONS_EMBEDDED, 0, quiet, 0);
				jbig2_data_in(g, data, head[2]);
				globals = jbig2_make_global_ctx(g);
			}
			Jbig2Ctx *c = jbig2_ctx_new(0, JBIG2_OPTIONS_EMBEDDED, globals, quiet, 0);
			jbig2_data_in(c, data + head[2], head[3]);
			jbig2_complete_page(c);
			Jbig2Image *im = jbig2_page_out(c);
			if (im && !run) sum += black(im->data, im->stride, im->width, im->height < head[1] ? im->height : head[1]);
			if (im) jbig2_release_page(c, im);
			jbig2_ctx_free(c);
			if (globals) jbig2_global_ctx_free(globals);
		}
		clock_gettime(CLOCK_MONOTONIC, &b);
		double t = (b.tv_sec - a.tv_sec) * 1e3 + (b.tv_nsec - a.tv_nsec) / 1e6;
		if ((run || runs == 1) && t < best) best = t;
	}
	printf("%.3f %ld\n", best, sum);
	return 0;
}
