// Decodes JPEG 2000 codestreams with OpenJPEG, for comparison.
//   opj <file.j2k> [out [runs [threads]]]
// out receives every component as little-endian int32. Prints the best time in ns.
#include <openjpeg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

typedef struct { unsigned char *p; size_t n, at; } mem;

static OPJ_SIZE_T rd(void *b, OPJ_SIZE_T n, void *u) {
	mem *m = u;
	if (m->at >= m->n) return (OPJ_SIZE_T)-1;
	if (n > m->n - m->at) n = m->n - m->at;
	memcpy(b, m->p + m->at, n);
	m->at += n;
	return n;
}
static OPJ_OFF_T skip(OPJ_OFF_T n, void *u) {
	mem *m = u;
	if (n < 0) return -1;
	if ((size_t)n > m->n - m->at) n = m->n - m->at;
	m->at += n;
	return n;
}
static OPJ_BOOL seek(OPJ_OFF_T n, void *u) {
	mem *m = u;
	if ((size_t)n > m->n) return OPJ_FALSE;
	m->at = n;
	return OPJ_TRUE;
}
static void quiet(const char *s, void *u) { (void)s; (void)u; }

static opj_image_t *decode(mem *m, int threads) {
	opj_dparameters_t p;
	opj_set_default_decoder_parameters(&p);
	opj_codec_t *c = opj_create_decompress(OPJ_CODEC_J2K);
	opj_set_error_handler(c, quiet, 0);
	opj_set_warning_handler(c, quiet, 0);
	opj_setup_decoder(c, &p);
	opj_decoder_set_strict_mode(c, OPJ_FALSE);
	if (threads > 1) opj_codec_set_threads(c, threads);
	m->at = 0;
	opj_stream_t *s = opj_stream_create(1 << 20, OPJ_TRUE);
	opj_stream_set_user_data(s, m, 0);
	opj_stream_set_user_data_length(s, m->n);
	opj_stream_set_read_function(s, rd);
	opj_stream_set_skip_function(s, skip);
	opj_stream_set_seek_function(s, seek);
	opj_image_t *im = 0;
	if (!opj_read_header(s, c, &im) || !opj_decode(c, s, im)) {
		opj_image_destroy(im);
		im = 0;
	}
	opj_stream_destroy(s);
	opj_destroy_codec(c);
	return im;
}

int main(int argc, char **argv) {
	FILE *f = fopen(argv[1], "rb");
	if (!f) return 1;
	mem m = {0};
	fseek(f, 0, SEEK_END);
	m.n = ftell(f);
	rewind(f);
	m.p = malloc(m.n);
	if (fread(m.p, 1, m.n, f) != m.n) return 1;
	fclose(f);
	int runs = argc > 3 ? atoi(argv[3]) : 1, threads = argc > 4 ? atoi(argv[4]) : 1;
	double best = 1e18;
	opj_image_t *im = 0;
	for (int i = 0; i < runs; i++) {
		opj_image_destroy(im);
		struct timespec a, b;
		clock_gettime(CLOCK_MONOTONIC, &a);
		im = decode(&m, threads);
		clock_gettime(CLOCK_MONOTONIC, &b);
		double t = (b.tv_sec - a.tv_sec) * 1e9 + (b.tv_nsec - a.tv_nsec);
		if (t < best) best = t;
	}
	if (!im) return 2;
	printf("%.0f\n", best);
	if (argc > 2 && argv[2][0] && (f = fopen(argv[2], "wb"))) {
		for (unsigned i = 0; i < im->numcomps; i++) {
			if (!im->comps[i].data) return 3;
			fwrite(im->comps[i].data, 4, (size_t)im->comps[i].w * im->comps[i].h, f);
		}
		fclose(f);
	}
	return 0;
}
