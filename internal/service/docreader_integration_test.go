package service

// Streams files to a real DocReader. Runs when TEST_DOCREADER_ADDR is set
// (for example localhost:50051 after `make dev-infra`); skipped otherwise.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/salman/knowledge-base/internal/models"
	pb "github.com/salman/knowledge-base/proto/docreader"
	"google.golang.org/grpc/codes"
)

func realDocReader(t *testing.T) *DocReaderClient {
	t.Helper()
	addr := os.Getenv("TEST_DOCREADER_ADDR")
	if addr == "" {
		t.Skip("TEST_DOCREADER_ADDR not set")
	}
	c := NewDocReaderClient(addr, 2*time.Minute)
	t.Cleanup(func() { c.Close() })
	return c
}

func TestDocReaderIntegration_StreamsLargeTextFile(t *testing.T) {
	c := realDocReader(t)
	var b strings.Builder
	for i := 0; b.Len() < 5<<20; i++ { // 5 MB: several upload pieces, many batches
		fmt.Fprintf(&b, "Paragraph %d talks about topic %d in some detail.\n\n", i, i%97)
	}
	text := b.String()

	var got []*pb.DocChunk
	batches := 0
	done, err := c.ParseStream(context.Background(), strings.NewReader(text), int64(len(text)),
		"big.txt", "txt", 512, 50, func(batch []*pb.DocChunk) error {
			batches++
			got = append(got, batch...)
			return nil
		})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	total := int(done.GetTotalChunks())
	if total != len(got) || total < 1000 {
		t.Fatalf("DocReader reported %d chunks, received %d", total, len(got))
	}
	if batches < 2 {
		t.Fatalf("chunks must arrive in batches, got %d", batches)
	}
	for i, ch := range got {
		if int(ch.GetSeq()) != i {
			t.Fatalf("chunk %d has seq %d", i, ch.GetSeq())
		}
	}
	if !strings.Contains(got[0].GetContent(), "Paragraph 0") {
		t.Fatalf("first chunk: %q", got[0].GetContent())
	}
	// How the file was read reaches the app, for the processing trace.
	if done.GetParser() != "text" || done.GetChars() < int64(len(text))/2 {
		t.Fatalf("parse stats: parser %q, %d chars", done.GetParser(), done.GetChars())
	}
}

func TestDocReaderIntegration_PartsOfALongTableJoinIntoOne(t *testing.T) {
	c := realDocReader(t)
	want := "| Name | Leave days |\n| --- | --- |"
	file := "Name;Leave days\n"
	for i := range 500 {
		file += fmt.Sprintf("J\xfcrgen %d;%d\n", i, i%30) // ü in a Windows encoding
		want += fmt.Sprintf("\n| Jürgen %d | %d |", i, i%30)
	}
	var chunks []*models.Chunk
	_, err := c.ParseStream(context.Background(), strings.NewReader(file), int64(len(file)), "leave.csv", "csv", 512, 50,
		func(batch []*pb.DocChunk) error {
			for _, b := range batch {
				chunks = append(chunks, &models.Chunk{Content: b.GetContent(), Metadata: b.GetMetadata()})
			}
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) < 10 || !fromCurrentSplitter(chunks) {
		t.Fatalf("%d chunks, first metadata %s", len(chunks), chunks[0].Metadata)
	}
	for i, chunk := range chunks {
		if !strings.HasPrefix(chunk.Content, "| Name | Leave days |\n") {
			t.Fatalf("chunk %d has no column names: %.80q", i, chunk.Content)
		}
	}
	if got := joinChunks(chunks); got != want {
		t.Errorf("joined table differs: %d characters, want %d", len(got), len(want))
	}
}

func TestDocReaderIntegration_ErrorCodes(t *testing.T) {
	c := realDocReader(t)
	cases := []struct {
		name, fileType, body string
		code                 codes.Code
	}{
		{"unsupported type", "exe", "MZ...", codes.InvalidArgument},
		{"no text", "txt", "   \n\n  ", codes.FailedPrecondition},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := c.ParseStream(context.Background(), strings.NewReader(tc.body), int64(len(tc.body)),
				"f."+tc.fileType, tc.fileType, 512, 50, func([]*pb.DocChunk) error { return nil })
			var de *DocReaderError
			if !errors.As(err, &de) || de.Code != tc.code || !de.Permanent() {
				t.Fatalf("got %v, want permanent %s", err, tc.code)
			}
		})
	}
}
