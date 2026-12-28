// Decodes a streampack file with one native library, chosen at build time with
// -DUSE_LIBDEFLATE, -DUSE_ZLIBNG, -DUSE_ZLIB, or -DUSE_BROTLI, for comparison with ours.
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

#if defined(USE_LIBDEFLATE)
#include <libdeflate.h>
#define NAME "libdeflate " LIBDEFLATE_VERSION_STRING
static struct libdeflate_decompressor *d;
static size_t decode(unsigned char *in, size_t n, unsigned char *out, size_t cap) {
	size_t got = 0, used = 0;
	if (!d) d = libdeflate_alloc_decompressor();
	libdeflate_zlib_decompress_ex(d, in, n, out, cap, &used, &got);
	return got;
}
#elif defined(USE_ZLIBNG)
#include <zlib-ng.h>
#define NAME "zlib-ng " ZLIBNG_VERSION
static size_t decode(unsigned char *in, size_t n, unsigned char *out, size_t cap) {
	static zng_stream z;
	static int ready;
	if (!ready) zng_inflateInit(&z), ready = 1;
	zng_inflateReset(&z);
	z.next_in = in, z.avail_in = n, z.next_out = out, z.avail_out = cap;
	zng_inflate(&z, Z_FINISH);
	return z.total_out;
}
#elif defined(USE_BROTLI)
#include <brotli/decode.h>
#define NAME "brotli"
static size_t decode(unsigned char *in, size_t n, unsigned char *out, size_t cap) {
	BrotliDecoderDecompress(n, in, &cap, out);
	return cap;
}
#else
#include <zlib.h>
#define NAME "zlib " ZLIB_VERSION
static size_t decode(unsigned char *in, size_t n, unsigned char *out, size_t cap) {
	static z_stream z;
	static int ready;
	if (!ready) inflateInit(&z), ready = 1;
	inflateReset(&z);
	z.next_in = in, z.avail_in = n, z.next_out = out, z.avail_out = cap;
	inflate(&z, Z_FINISH);
	return z.total_out;
}
#endif

static double now(void) {
	struct timespec t;
	clock_gettime(CLOCK_MONOTONIC, &t);
	return t.tv_sec + t.tv_nsec * 1e-9;
}

int main(int argc, char **argv) {
	FILE *f = fopen(argv[1], "rb");
	fseek(f, 0, SEEK_END);
	long n = ftell(f);
	rewind(f);
	unsigned char *data = malloc(n + 64);
	if (fread(data, 1, n, f) != (size_t)n) return 1;
	size_t cap = 512 << 20;
	unsigned char *out = malloc(cap);
	memset(out, 1, cap);
	double best = 1e9;
	size_t total = 0;
	for (int round = 0; round < 25; round++) {
		double t = now();
		total = 0;
		for (long p = 0; p + 4 <= n;) {
			unsigned len;
			memcpy(&len, data + p, 4);
			total += decode(data + p + 4, len, out, cap);
			p += 4 + len;
		}
		t = now() - t;
		if (t < best) best = t;
	}
	printf("%-20s %8.1f MB/s  (%zu bytes decoded)\n", NAME, total / best / 1e6, total);
}
