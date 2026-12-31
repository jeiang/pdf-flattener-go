// Command corpus flattens every PDF below the given directories and checks the results
// with other PDF software. It prints one tab-separated line per file.
//
// The other programs parse files from unknown sources in C and C++, so they run in
// bubblewrap without network, home directory, or write access.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	flatten "github.com/jeiang/pdf-flattener-go"
)

var (
	jobs    = flag.Int("j", runtime.NumCPU(), "files in parallel")
	workers = flag.Int("workers", 1, "goroutines per file")
	outDir  = flag.String("out", "", "keep the results in this directory")
	list    = flag.String("list", "", "read file names from this file instead of walking directories")
	qpdf    = flag.String("qpdf", "", "qpdf binary, to check the structure of input and output")
	mutool  = flag.String("mutool", "mutool", "mutool binary")
	poppler = flag.String("pdftoppm", "pdftoppm", "pdftoppm binary")
	gs      = flag.String("gs", "gs", "Ghostscript binary")
	render  = flag.String("render", "", "renderers to compare pages with: mupdf-content, mupdf-print, poppler, gs-print")
	dpi     = flag.Int("dpi", 40, "resolution of renderings")
	limit   = flag.Duration("timeout", 60*time.Second, "time limit for each external command")
	bwrap   = flag.String("bwrap", "bwrap", "bubblewrap binary")
	maxSize = flag.Int64("max", 1<<30, "skip larger inputs")
	twice   = flag.Bool("deterministic", false, "flatten again with other worker counts and compare")
	screen  = flag.Bool("screen", false, "keep what shows on a screen instead of what prints")
)

// passwords opens encrypted test files of pdf.js.
var passwords = map[string]string{
	"issue15893_reduced.pdf": "test",
	"issue3371.pdf":          "ELXRTQWS",
	"issue6010_1.pdf":        "abc",
	"issue6010_2.pdf":        "æøå",
	"bug1782186.pdf":         "Hello",
	"issue21579.pdf":         "pässwört",
	"saslprep-r6.pdf":        "S\u00aaSL\u00adprep",
}

type result struct {
	path    string
	size    int
	out     int
	pages   int
	elapsed time.Duration
	status  string
	notes   []string
}

var scriptPath string

func main() {
	flag.Parse()
	files := collect()
	scriptPath = writeScript()
	defer os.Remove(scriptPath)
	results := make([]result, len(files))
	var wg sync.WaitGroup
	next := make(chan int)
	for range *jobs {
		wg.Go(func() {
			for i := range next {
				results[i] = check(files[i])
			}
		})
	}
	for i := range files {
		next <- i
	}
	close(next)
	wg.Wait()

	w := bufio.NewWriter(os.Stdout)
	defer w.Flush()
	count := map[string]int{}
	var in, out int64
	for _, r := range results {
		fmt.Fprintf(w, "%s\t%d\t%d\t%d\t%d\t%s\t%s\n", r.path, r.size, r.out, r.pages, r.elapsed.Microseconds(), r.status, strings.Join(r.notes, "; "))
		count[r.status]++
		for _, n := range r.notes {
			name, _, _ := strings.Cut(n, ":")
			count["note "+name]++
		}
		in += int64(r.size)
		out += int64(r.out)
	}
	var names []string
	for s := range count {
		names = append(names, s)
	}
	sort.Strings(names)
	fmt.Fprintf(os.Stderr, "%d files, %d MB in, %d MB out\n", len(results), in/1e6, out/1e6)
	for _, s := range names {
		fmt.Fprintf(os.Stderr, "%6d  %s\n", count[s], s)
	}
}

func collect() (files []string) {
	if *list != "" {
		b, err := os.ReadFile(*list)
		if err != nil {
			panic(err)
		}
		for l := range strings.Lines(string(b)) {
			files = append(files, strings.TrimSpace(l))
		}
		return files
	}
	for _, dir := range flag.Args() {
		filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
			if err == nil && e.Type().IsRegular() && strings.EqualFold(filepath.Ext(p), ".pdf") {
				if i, err := e.Info(); err == nil && i.Size() <= *maxSize {
					files = append(files, p)
				}
			}
			return nil
		})
	}
	return files
}

func check(path string) (r result) {
	r.path = path
	src, err := os.ReadFile(path)
	if err != nil {
		r.status = err.Error()
		return r
	}
	r.size = len(src)
	sum := sha256.Sum256(src)
	defer func() {
		if p := recover(); p != nil {
			r.status = "PANIC"
			r.notes = append(r.notes, fmt.Sprint(p)+" "+strings.ReplaceAll(string(debug.Stack()), "\n", "|"))
		}
	}()
	o := flatten.Options{Workers: *workers, Screen: *screen, Password: passwords[filepath.Base(path)]}
	start := time.Now()
	out, rep, err := flatten.Append(nil, src, o)
	r.elapsed = time.Since(start)
	r.pages, r.out = rep.Pages, len(out)
	r.status = "ok"
	if sha256.Sum256(src) != sum {
		r.notes = append(r.notes, "input modified")
	}
	if rep.Rebuilt {
		r.notes = append(r.notes, "rebuilt")
	}
	if rep.Decrypted {
		r.notes = append(r.notes, "decrypted")
	}
	if rep.Unconverted > 0 {
		r.notes = append(r.notes, fmt.Sprintf("unconverted: %d", rep.Unconverted))
	}
	if err != nil {
		r.status = err.Error()
		return r
	}
	if *twice {
		for _, n := range []int{2, 5} {
			o.Workers = n
			again, _, err := flatten.Append(nil, src, o)
			if err != nil || !bytes.Equal(again, out) {
				r.notes = append(r.notes, fmt.Sprintf("nondeterministic: workers %d", n))
			}
		}
	}
	name := filepath.Join(*outDir, fmt.Sprintf("%x.pdf", sum[:8]))
	if *outDir == "" {
		if *qpdf == "" && *render == "" {
			return r
		}
		f, err := os.CreateTemp("", "flat-*.pdf")
		if err != nil {
			panic(err)
		}
		f.Close()
		name = f.Name()
		defer os.Remove(name)
	}
	if err := os.WriteFile(name, out, 0o644); err != nil {
		panic(err)
	}
	if *qpdf != "" {
		if msg := firstLine(run(*qpdf, "--check", "--no-warn", name)); msg != "" {
			_, before := run(*qpdf, "--check", "--no-warn", path)
			if before == nil {
				r.notes = append(r.notes, "qpdf: "+msg)
			} else {
				r.notes = append(r.notes, "qpdf both: "+msg)
			}
		}
	}
	if *render != "" {
		for kind := range strings.SplitSeq(*render, ",") {
			if note := compare(kind, path, name); note != "" {
				r.notes = append(r.notes, kind+" "+note)
			}
		}
	}
	return r
}

// sandboxed prepares an external program that can only read.
func sandboxed(ctx context.Context, name string, args ...string) *exec.Cmd {
	name, err := exec.LookPath(name) // which has no PATH
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	all := []string{"--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--tmpfs", "/tmp"}
	if home := os.Getenv("HOME"); home != "" {
		all = append(all, "--tmpfs", filepath.Join(home, ".ssh"))
	}
	for _, a := range args {
		if strings.HasPrefix(a, "/tmp/") {
			all = append(all, "--ro-bind", a, a)
		}
	}
	all = append(all, "--unshare-all", "--die-with-parent", "--clearenv", name)
	return exec.CommandContext(ctx, *bwrap, append(all, args...)...)
}

func run(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), *limit)
	defer cancel()
	c := sandboxed(ctx, name, args...)
	var out, errs bytes.Buffer
	c.Stdout, c.Stderr = &out, &errs
	err := c.Run()
	if err != nil {
		return out.String() + errs.String(), err
	}
	return out.String(), nil
}

func firstLine(s string, err error) string {
	if err == nil {
		return ""
	}
	for l := range strings.Lines(s) {
		if strings.Contains(l, "rror") || strings.Contains(l, "WARN") {
			return strings.TrimSpace(l)
		}
	}
	return "failed: " + err.Error()
}

// mupdfScript writes every page as a PPM. Its arguments are the file, the scale, the
// usage that decides about layers and annotations, whether to draw annotations, and
// the password.
const mupdfScript = `
var doc = Document.openDocument(scriptArgs[0]);
if (doc.needsPassword()) doc.authenticatePassword(scriptArgs[4]);
var s = Number(scriptArgs[1]);
for (var i = 0, n = doc.countPages(); i < n; ++i) {
	var pix;
	try {
		pix = doc.loadPage(i).toPixmap([s,0,0,s,0,0], ColorSpace.DeviceRGB, false, scriptArgs[3] == "1", scriptArgs[2], "CropBox");
	} catch (e) {
		pix = new Pixmap(ColorSpace.DeviceRGB, [0,0,1,1], false);
		pix.clear(7);
	}
	pix.saveAsPNM("/dev/stdout");
}
`

func writeScript() string {
	name := filepath.Join(os.TempDir(), fmt.Sprintf("render-%d.js", os.Getpid()))
	if err := os.WriteFile(name, []byte(mupdfScript), 0o644); err != nil {
		panic(err)
	}
	return name
}

func renderer(ctx context.Context, kind, path string) *exec.Cmd {
	res := fmt.Sprint(*dpi)
	scale := fmt.Sprint(float64(*dpi) / 72)
	password := passwords[filepath.Base(path)]
	switch kind {
	case "mupdf-content":
		return sandboxed(ctx, *mutool, "run", scriptPath, path, scale, "View", "0", password)
	case "mupdf-print":
		return sandboxed(ctx, *mutool, "run", scriptPath, path, scale, "Print", "1", password)
	case "poppler":
		return sandboxed(ctx, *poppler, "-q", "-cropbox", "-upw", password, "-r", res, path)
	case "gs-print":
		return sandboxed(ctx, *gs, "-q", "-dSAFER", "-sPDFPassword="+password, "-dBATCH", "-dNOPAUSE", "-dPrinted", "-dUseCropBox", "-dTextAlphaBits=4", "-dGraphicsAlphaBits=4",
			"-sDEVICE=ppmraw", "-r"+res, "-sOutputFile=-", path)
	}
	panic("unknown renderer " + kind)
}

// images reads the concatenated PPM images a renderer writes.
type images struct {
	cmd    *exec.Cmd
	r      *bufio.Reader
	buf    []byte
	w, h   int
	failed error
}

func open(ctx context.Context, kind, path string) *images {
	c := renderer(ctx, kind, path)
	p, err := c.StdoutPipe()
	if err == nil {
		err = c.Start()
	}
	if err != nil {
		panic(err)
	}
	return &images{cmd: c, r: bufio.NewReaderSize(p, 1<<16)}
}

func (m *images) next() bool {
	var maxval int
	if _, err := fmt.Fscanf(m.r, "P6\n"); err != nil {
		if err != io.EOF {
			m.failed = err
		}
		return false
	}
	for b, _ := m.r.Peek(1); len(b) > 0 && b[0] == '#'; b, _ = m.r.Peek(1) {
		m.r.ReadString('\n')
	}
	if _, err := fmt.Fscanf(m.r, "%d %d\n%d\n", &m.w, &m.h, &maxval); err != nil {
		m.failed = err
		return false
	}
	n := 3 * m.w * m.h
	if cap(m.buf) < n {
		m.buf = make([]byte, n)
	}
	m.buf = m.buf[:n]
	if _, err := io.ReadFull(m.r, m.buf); err != nil {
		m.failed = err
		return false
	}
	return true
}

// compare renders both files and describes how the pages differ, "" if they do not.
func compare(kind, a, b string) string {
	ctx, cancel := context.WithTimeout(context.Background(), *limit)
	defer cancel()
	x, y := open(ctx, kind, a), open(ctx, kind, b)
	defer func() {
		cancel()
		x.cmd.Wait()
		y.cmd.Wait()
	}()
	pages, differ, worst, worstShare, worstMax := 0, 0, 0, 0.0, 0
	for {
		p, q := x.next(), y.next()
		if ctx.Err() != nil {
			return "timeout"
		}
		if !p && !q {
			break
		}
		if !p {
			return fmt.Sprintf("pages: more than the %d of the input", pages)
		}
		if !q {
			return fmt.Sprintf("pages: only %d", pages)
		}
		pages++
		if x.w != y.w || x.h != y.h {
			return fmt.Sprintf("size: page %d is %dx%d, was %dx%d", pages, y.w, y.h, x.w, x.h)
		}
		if bytes.Equal(x.buf, y.buf) {
			continue
		}
		changed, most := 0, 0
		for i := 0; i < len(x.buf); i += 3 {
			d := max(diff(x.buf[i], y.buf[i]), diff(x.buf[i+1], y.buf[i+1]), diff(x.buf[i+2], y.buf[i+2]))
			most = max(most, d)
			if d > 8 {
				changed++
			}
		}
		differ++
		if share := float64(changed) / float64(x.w*x.h); share > worstShare || worst == 0 {
			worst, worstShare, worstMax = pages, share, most
		}
	}
	if differ == 0 {
		if pages == 0 {
			return "none: neither file renders"
		}
		return ""
	}
	size := "major"
	switch {
	case worstShare == 0:
		size = "invisible"
	case worstShare < 0.002:
		size = "minor"
	}
	return fmt.Sprintf("%s: %d/%d pages, worst p%d %.2f%% max %d", size, differ, pages, worst, 100*worstShare, worstMax)
}

func diff(a, b byte) int { return max(int(a)-int(b), int(b)-int(a)) }
