package main

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/salman/knowledge-base/proto/docreader"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// fakeDocReader returns one chunk per KB received, in batches of 100, and
// rejects "exe" files the way DocReader does.
type fakeDocReader struct {
	pb.UnimplementedDocReaderServer
	inFlight, peak atomic.Int32
}

func (f *fakeDocReader) ParseDocumentStream(stream pb.DocReader_ParseDocumentStreamServer) error {
	n := f.inFlight.Add(1)
	defer f.inFlight.Add(-1)
	for {
		p := f.peak.Load()
		if n <= p || f.peak.CompareAndSwap(p, n) {
			break
		}
	}
	var fileType string
	size := 0
	for {
		req, err := stream.Recv()
		if err != nil {
			break
		}
		if h := req.GetHeader(); h != nil {
			fileType = h.GetFileType()
		}
		size += len(req.GetData())
	}
	if fileType == "exe" {
		return status.Error(codes.InvalidArgument, "Unsupported file type: exe")
	}
	time.Sleep(20 * time.Millisecond) // long enough for parses to overlap
	total := size / 1000
	for seq := 0; seq < total; seq += 100 {
		batch := &pb.ChunkBatch{}
		for i := seq; i < min(seq+100, total); i++ {
			batch.Chunks = append(batch.Chunks, &pb.DocChunk{Seq: int32(i), Content: "x"})
		}
		if err := stream.Send(&pb.ParseStreamResponse{Payload: &pb.ParseStreamResponse_Batch{Batch: batch}}); err != nil {
			return err
		}
	}
	return stream.Send(&pb.ParseStreamResponse{Payload: &pb.ParseStreamResponse_Done{
		Done: &pb.ParseDone{TotalChunks: int32(total)}}})
}

func startFake(t *testing.T) (string, *fakeDocReader) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeDocReader{}
	srv := grpc.NewServer()
	pb.RegisterDocReaderServer(srv, fake)
	go srv.Serve(lis)
	t.Cleanup(srv.Stop)
	return lis.Addr().String(), fake
}

func TestRunReportsEachLevel(t *testing.T) {
	addr, fake := startFake(t)
	inputs := []input{{name: "generated.md", fileType: "markdown", data: generate(250_000)}}
	var out bytes.Buffer
	err := run(context.Background(), &out, inputs, options{
		addr: addr, levels: []int{1, 4}, perLevel: 8, timeout: time.Minute,
		chunkSize: 512, chunkOverlap: 50, warmup: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	report := out.String()
	for _, want := range []string{"conc", "docs/min", "p95"} {
		if !strings.Contains(report, want) {
			t.Fatalf("report lacks %q:\n%s", want, report)
		}
	}
	lines := strings.Split(strings.TrimSpace(report), "\n")
	if len(lines) != 4 { // title, header, one row per level
		t.Fatalf("want 4 lines, got:\n%s", report)
	}
	for _, row := range lines[2:] {
		f := strings.Fields(row)
		if f[1] != "8" || f[2] != "0" || f[len(f)-1] != "250" {
			t.Fatalf("row %q: want 8 ok, 0 errors, 250 chunks/doc", row)
		}
	}
	if fake.peak.Load() < 2 {
		t.Fatalf("level 4 must run parses at once, peak was %d", fake.peak.Load())
	}
}

func TestRunCountsErrorsByCode(t *testing.T) {
	addr, _ := startFake(t)
	inputs := []input{{name: "bad.exe", fileType: "exe", data: []byte("MZ")}}
	var out bytes.Buffer
	err := run(context.Background(), &out, inputs, options{
		addr: addr, levels: []int{2}, perLevel: 3, timeout: time.Minute, chunkSize: 512,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "3 × InvalidArgument") {
		t.Fatalf("want 3 InvalidArgument errors:\n%s", out.String())
	}
}

func TestLoadInputs(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{"a.txt": "hello", "b.md": "# hi", "skip.bin": "x"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	inputs, err := loadInputs(dir, 0.01)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, in := range inputs {
		got[in.name] = in.fileType
	}
	if len(got) != 3 || got["a.txt"] != "txt" || got["b.md"] != "markdown" || got["generated.md"] != "markdown" {
		t.Fatalf("inputs: %v", got)
	}
	if _, err := loadInputs(filepath.Join(dir, "skip.bin"), 0); err == nil {
		t.Fatal("an unsupported file named directly must be an error")
	}
}

func TestPercentileAndLevels(t *testing.T) {
	d := []time.Duration{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	if percentile(d, 0.5) != 5 || percentile(d, 0.95) != 10 || percentile(d, 1) != 10 || percentile(nil, 0.5) != 0 {
		t.Fatal("percentile")
	}
	if l, err := parseLevels("1, 2,8"); err != nil || len(l) != 3 || l[2] != 8 {
		t.Fatalf("levels %v %v", l, err)
	}
	if _, err := parseLevels("1,0"); err == nil {
		t.Fatal("0 must be rejected")
	}
}
