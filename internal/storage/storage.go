// Package storage keeps uploaded document files on local disk or in an
// S3-compatible object store (MinIO, AWS S3, R2).
//
// A stored file is identified by a ref saved in documents.file_path: a disk
// path for local files, "s3://<bucket>/<key>" for objects. Reads and deletes
// follow the ref, so documents saved before a backend change keep working.
package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Store saves, reads and deletes document files.
type Store interface {
	// Put saves r under key and returns the ref to keep for Get and Delete.
	Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) (string, error)
	Get(ctx context.Context, ref string) ([]byte, error)
	// Open streams the file, for files too large to hold in memory. The
	// caller closes the reader.
	Open(ctx context.Context, ref string) (io.ReadCloser, error)
	Delete(ctx context.Context, ref string) error
}

const s3Scheme = "s3://"

// ErrNoObjectStore is returned for an s3:// ref when no object store is configured.
var ErrNoObjectStore = errors.New("file is in object storage, but STORAGE_BACKEND has no object store configured")

// Local stores files in one directory on disk.
type Local struct{ Dir string }

func (l Local) Put(_ context.Context, key string, r io.Reader, _ int64, _ string) (string, error) {
	if err := os.MkdirAll(l.Dir, 0o755); err != nil {
		return "", fmt.Errorf("create upload dir: %w", err)
	}
	path := filepath.Join(l.Dir, filepath.Base(key))
	f, err := os.Create(path)
	if err != nil {
		return "", fmt.Errorf("create file: %w", err)
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		os.Remove(path)
		return "", fmt.Errorf("save file: %w", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(path)
		return "", fmt.Errorf("save file: %w", err)
	}
	return path, nil
}

func (Local) Get(_ context.Context, ref string) ([]byte, error) { return os.ReadFile(ref) }

func (Local) Open(_ context.Context, ref string) (io.ReadCloser, error) { return os.Open(ref) }

func (Local) Delete(_ context.Context, ref string) error {
	if err := os.Remove(ref); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Router writes to Default and reads or deletes wherever a ref points.
type Router struct {
	Default Store
	Local   Local
	Objects *S3 // nil when no object store is configured
}

func (r Router) Put(ctx context.Context, key string, rd io.Reader, size int64, contentType string) (string, error) {
	return r.Default.Put(ctx, key, rd, size, contentType)
}

func (r Router) Get(ctx context.Context, ref string) ([]byte, error) {
	if strings.HasPrefix(ref, s3Scheme) {
		if r.Objects == nil {
			return nil, ErrNoObjectStore
		}
		return r.Objects.Get(ctx, ref)
	}
	return r.Local.Get(ctx, ref)
}

func (r Router) Open(ctx context.Context, ref string) (io.ReadCloser, error) {
	if strings.HasPrefix(ref, s3Scheme) {
		if r.Objects == nil {
			return nil, ErrNoObjectStore
		}
		return r.Objects.Open(ctx, ref)
	}
	return r.Local.Open(ctx, ref)
}

func (r Router) Delete(ctx context.Context, ref string) error {
	if ref == "" {
		return nil
	}
	if strings.HasPrefix(ref, s3Scheme) {
		if r.Objects == nil {
			return ErrNoObjectStore
		}
		return r.Objects.Delete(ctx, ref)
	}
	return r.Local.Delete(ctx, ref)
}
