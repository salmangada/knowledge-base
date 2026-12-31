package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLocal_RoundTrip(t *testing.T) {
	ctx := context.Background()
	l := Local{Dir: filepath.Join(t.TempDir(), "uploads")}
	ref, err := l.Put(ctx, "user/kb/doc.pdf", bytes.NewReader([]byte("hello")), 5, "")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(ref) != l.Dir {
		t.Fatalf("file must stay inside the upload dir, got %s", ref)
	}
	if got, err := l.Get(ctx, ref); err != nil || string(got) != "hello" {
		t.Fatalf("get = %q, %v", got, err)
	}
	if got := readOpen(t, l, ref); got != "hello" {
		t.Fatalf("open = %q", got)
	}
	if err := l.Delete(ctx, ref); err != nil {
		t.Fatal(err)
	}
	if err := l.Delete(ctx, ref); err != nil {
		t.Fatalf("deleting a missing file must succeed: %v", err)
	}
}

func TestRouter_FollowsTheRef(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	old := filepath.Join(dir, "old.txt")
	if err := os.WriteFile(old, []byte("legacy"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := Router{Default: Local{Dir: dir}, Local: Local{Dir: dir}}
	// A document saved on disk before switching backends is still readable.
	if got, err := r.Get(ctx, old); err != nil || string(got) != "legacy" {
		t.Fatalf("get legacy = %q, %v", got, err)
	}
	if got := readOpen(t, r, old); got != "legacy" {
		t.Fatalf("open legacy = %q", got)
	}
	if _, err := r.Open(ctx, "s3://documents/u/k/d.pdf"); !errors.Is(err, ErrNoObjectStore) {
		t.Fatalf("open: want ErrNoObjectStore, got %v", err)
	}
	// An object ref without an object store fails clearly instead of reading disk.
	if _, err := r.Get(ctx, "s3://documents/u/k/d.pdf"); !errors.Is(err, ErrNoObjectStore) {
		t.Fatalf("want ErrNoObjectStore, got %v", err)
	}
	if err := r.Delete(ctx, ""); err != nil {
		t.Fatal(err)
	}
}

func TestParseRef(t *testing.T) {
	b, k, err := parseRef("s3://documents/u1/kb1/d1.pdf")
	if err != nil || b != "documents" || k != "u1/kb1/d1.pdf" {
		t.Fatalf("%q %q %v", b, k, err)
	}
	for _, bad := range []string{"/tmp/x", "s3://", "s3://bucket", "s3://bucket/"} {
		if _, _, err := parseRef(bad); err == nil {
			t.Fatalf("%q must be rejected", bad)
		}
	}
}

// TestS3_RoundTrip runs against a real MinIO when TEST_MINIO_ENDPOINT is set
// (with TEST_MINIO_ACCESS_KEY / TEST_MINIO_SECRET_KEY).
func TestS3_RoundTrip(t *testing.T) {
	endpoint := os.Getenv("TEST_MINIO_ENDPOINT")
	if endpoint == "" {
		t.Skip("TEST_MINIO_ENDPOINT not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s, err := NewS3(S3Config{Endpoint: endpoint, AccessKey: os.Getenv("TEST_MINIO_ACCESS_KEY"), SecretKey: os.Getenv("TEST_MINIO_SECRET_KEY"), Bucket: "kb-storage-test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureBucket(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureBucket(ctx); err != nil {
		t.Fatalf("second EnsureBucket must be a no-op: %v", err)
	}
	ref, err := s.Put(ctx, "u1/kb1/d1.pdf", bytes.NewReader([]byte("object")), 6, "application/pdf")
	if err != nil || ref != "s3://kb-storage-test/u1/kb1/d1.pdf" {
		t.Fatalf("put = %q, %v", ref, err)
	}
	r := Router{Default: s, Objects: s}
	if got, err := r.Get(ctx, ref); err != nil || string(got) != "object" {
		t.Fatalf("get = %q, %v", got, err)
	}
	if got := readOpen(t, r, ref); got != "object" {
		t.Fatalf("open = %q", got)
	}
	if err := r.Delete(ctx, ref); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, ref); err == nil {
		t.Fatal("object must be gone after delete")
	}
	// Open reports a missing object at once, not on the first read.
	if _, err := s.Open(ctx, ref); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("open of a deleted object = %v, want fs.ErrNotExist", err)
	}
}

// readOpen reads a whole file through Store.Open.
func readOpen(t *testing.T, s Store, ref string) string {
	t.Helper()
	rc, err := s.Open(context.Background(), ref)
	if err != nil {
		t.Fatalf("open %s: %v", ref, err)
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read %s: %v", ref, err)
	}
	return string(b)
}
