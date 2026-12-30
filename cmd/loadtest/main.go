// Command loadtest measures how DocReader holds up under concurrent parses.
//
// It streams files to DocReader with the same client the server uses
// (DocReaderClient.ParseStream), at one or more concurrency levels, and
// reports throughput and latency for each:
//
//	go run ./cmd/loadtest -gen-mb 5 -c 1,2,4,8
//	go run ./cmd/loadtest -file testdata/,big.pdf -c 1,4 -n 20
//
// Watch `docker stats` alongside: DocReader holds each file, its text and its
// chunks in memory, so memory grows with concurrency.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/salman/knowledge-base/internal/service"
	pb "github.com/salman/knowledge-base/proto/docreader"
	"google.golang.org/grpc/codes"
)

// input is one file to parse, held in memory so disk reads don't skew timings.
type input struct {
	name     string
	fileType string
	data     []byte
}

// result is the outcome of one parse.
type result struct {
	took   time.Duration
	bytes  int
	chunks int
	err    error
}

type options struct {
	addr         string
	levels       []int
	perLevel     int
	timeout      time.Duration
	chunkSize    int
	chunkOverlap int
	warmup       bool
}

func main() {
	addr := flag.String("addr", envOr("DOCREADER_ADDR", "localhost:50051"), "DocReader address")
	files := flag.String("file", "", "comma-separated files or directories (every supported file inside) to parse, in turn")
	genMB := flag.Float64("gen-mb", 0, "parse a generated markdown document of this many MB (pages, headings, paragraphs)")
	levels := flag.String("c", "1,2,4,8", "comma-separated concurrency levels, run one after another")
	perLevel := flag.Int("n", 0, "parses per level (default: 4 per concurrent worker, at least 8)")
	timeout := flag.Duration("timeout", 10*time.Minute, "time limit for one parse")
	chunkSize := flag.Int("chunk-size", 512, "chunk size sent to DocReader")
	overlap := flag.Int("overlap", 50, "chunk overlap sent to DocReader")
	warmup := flag.Bool("warmup", true, "parse once before measuring, so parser start-up (OCR models, imports) is not timed")
	flag.Parse()

	inputs, err := loadInputs(*files, *genMB)
	if err == nil && len(inputs) == 0 {
		err = errors.New("nothing to parse: give -file or -gen-mb")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "loadtest:", err)
		os.Exit(2)
	}
	lv, err := parseLevels(*levels)
	if err != nil {
		fmt.Fprintln(os.Stderr, "loadtest:", err)
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	opts := options{addr: *addr, levels: lv, perLevel: *perLevel, timeout: *timeout,
		chunkSize: *chunkSize, chunkOverlap: *overlap, warmup: *warmup}
	if err := run(ctx, os.Stdout, inputs, opts); err != nil {
		fmt.Fprintln(os.Stderr, "loadtest:", err)
		os.Exit(1)
	}
}

// run parses inputs at each concurrency level and writes one report row per
// level.
func run(ctx context.Context, out io.Writer, inputs []input, opts options) error {
	client := service.NewDocReaderClient(opts.addr, opts.timeout)
	defer client.Close()

	var totalBytes int
	for _, in := range inputs {
		totalBytes += len(in.data)
	}
	fmt.Fprintf(out, "DocReader %s — %d file(s), %.1f MB, chunk size %d, overlap %d\n",
		opts.addr, len(inputs), mb(totalBytes), opts.chunkSize, opts.chunkOverlap)

	if opts.warmup {
		if r := parseOne(ctx, client, inputs[0], opts); r.err != nil {
			return fmt.Errorf("warm-up parse of %s failed: %w", inputs[0].name, r.err)
		}
	}

	fmt.Fprintf(out, rowFormat, "conc", "ok", "err", "docs/min", "MB/s", "p50", "p95", "p99", "max", "chunks/doc")
	for _, c := range opts.levels {
		if ctx.Err() != nil {
			break
		}
		n := opts.perLevel
		if n <= 0 {
			n = max(4*c, 8)
		}
		started := time.Now()
		results := runLevel(ctx, client, inputs, c, n, opts)
		writeRow(out, c, results, time.Since(started))
		for code, count := range errorCodes(results) {
			fmt.Fprintf(out, "      %d × %s\n", count, code)
		}
	}
	return nil
}

// rowFormat lays out the report table: one header row, one row per level.
const rowFormat = "%5v %5v %5v %9v %7v %8v %8v %8v %8v %11v\n"

// runLevel runs n parses with c workers, taking inputs in turn.
func runLevel(ctx context.Context, client *service.DocReaderClient, inputs []input, c, n int, opts options) []result {
	jobs := make(chan input)
	results := make([]result, 0, n)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for w := 0; w < c; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for in := range jobs {
				r := parseOne(ctx, client, in, opts)
				mu.Lock()
				results = append(results, r)
				mu.Unlock()
			}
		}()
	}
	for i := 0; i < n && ctx.Err() == nil; i++ {
		jobs <- inputs[i%len(inputs)]
	}
	close(jobs)
	wg.Wait()
	return results
}

func parseOne(ctx context.Context, client *service.DocReaderClient, in input, opts options) result {
	started := time.Now()
	received := 0
	done, err := client.ParseStream(ctx, bytes.NewReader(in.data), int64(len(in.data)),
		in.name, in.fileType, opts.chunkSize, opts.chunkOverlap, func(batch []*pb.DocChunk) error {
			received += len(batch)
			return nil
		})
	if err == nil && received != int(done.GetTotalChunks()) {
		err = fmt.Errorf("received %d of %d chunks", received, done.GetTotalChunks())
	}
	return result{took: time.Since(started), bytes: len(in.data), chunks: received, err: err}
}

func writeRow(w io.Writer, c int, results []result, elapsed time.Duration) {
	var lat []time.Duration
	var bytes, chunks, failed int
	for _, r := range results {
		if r.err != nil {
			failed++
			continue
		}
		lat = append(lat, r.took)
		bytes += r.bytes
		chunks += r.chunks
	}
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	ok := len(lat)
	perDoc := 0
	if ok > 0 {
		perDoc = chunks / ok
	}
	secs := elapsed.Seconds()
	fmt.Fprintf(w, rowFormat, c, ok, failed,
		fmt.Sprintf("%.1f", float64(ok)/secs*60), fmt.Sprintf("%.2f", mb(bytes)/secs),
		short(percentile(lat, 0.50)), short(percentile(lat, 0.95)),
		short(percentile(lat, 0.99)), short(percentile(lat, 1)), perDoc)
}

// errorCodes counts failures by gRPC code (or "other").
func errorCodes(results []result) map[string]int {
	counts := map[string]int{}
	for _, r := range results {
		if r.err == nil {
			continue
		}
		var de *service.DocReaderError
		if errors.As(r.err, &de) {
			counts[de.Code.String()]++
		} else if errors.Is(r.err, context.Canceled) {
			counts[codes.Canceled.String()]++
		} else {
			counts["other: "+r.err.Error()]++
		}
	}
	return counts
}

// percentile returns the p-th (0..1) value of sorted, nearest-rank.
func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	i := int(float64(len(sorted))*p+0.5) - 1
	return sorted[min(max(i, 0), len(sorted)-1)]
}

func parseLevels(s string) ([]int, error) {
	var levels []int
	for _, f := range strings.Split(s, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(f))
		if err != nil || n < 1 {
			return nil, fmt.Errorf("bad concurrency level %q", f)
		}
		levels = append(levels, n)
	}
	return levels, nil
}

// loadInputs reads the listed files (directories contribute every supported
// file inside, not recursively) and adds a generated document if genMB > 0.
func loadInputs(list string, genMB float64) ([]input, error) {
	var inputs []input
	for _, p := range strings.Split(list, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		info, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		paths := []string{p}
		if info.IsDir() {
			entries, err := os.ReadDir(p)
			if err != nil {
				return nil, err
			}
			paths = paths[:0]
			for _, e := range entries {
				if !e.IsDir() && service.DetectFileType(e.Name()) != "unknown" {
					paths = append(paths, filepath.Join(p, e.Name()))
				}
			}
		}
		for _, path := range paths {
			t := service.DetectFileType(path)
			if t == "unknown" {
				return nil, fmt.Errorf("%s: unsupported file type", path)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			inputs = append(inputs, input{name: filepath.Base(path), fileType: t, data: data})
		}
	}
	if genMB > 0 {
		inputs = append(inputs, input{name: "generated.md", fileType: "markdown", data: generate(int(genMB * 1e6))})
	}
	return inputs, nil
}

// generate builds a markdown document of about size bytes, shaped like a
// parsed PDF: page markers, chapter headings and paragraphs.
func generate(size int) []byte {
	var b strings.Builder
	b.Grow(size + 1024)
	for page := 1; b.Len() < size; page++ {
		fmt.Fprintf(&b, "<!-- PAGE %d -->\n\n", page)
		if page%10 == 1 {
			fmt.Fprintf(&b, "# Chapter %d\n\n", page/10+1)
		}
		for p := 0; p < 8 && b.Len() < size; p++ {
			fmt.Fprintf(&b, "Page %d, paragraph %d. The ingestion pipeline streams files to DocReader, "+
				"which parses, splits and returns chunks with page and section metadata.\n\n", page, p)
		}
	}
	return []byte(b.String())
}

func mb(n int) float64 { return float64(n) / 1e6 }

func short(d time.Duration) string {
	switch {
	case d == 0:
		return "-"
	case d < time.Second:
		return d.Round(time.Millisecond).String()
	default:
		return d.Round(10 * time.Millisecond).String()
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
