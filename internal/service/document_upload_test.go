package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
)

func uploadBytes(t *testing.T, svc *DocumentService, user, kb, name, body string) (*models.Document, error) {
	t.Helper()
	hdr := &multipart.FileHeader{Filename: name, Size: int64(len(body))}
	return svc.Upload(context.Background(), user, kb, nopFile{bytes.NewReader([]byte(body))}, hdr)
}

func storedFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestUpload_StoresSHA256OfFile(t *testing.T) {
	f := newDocFixture(t, true)
	doc, err := uploadBytes(t, f.svc, "A", "kbA", "notes.txt", "kafka notes")
	if err != nil {
		t.Fatal(err)
	}
	f.waitCalled(t)

	sum := sha256.Sum256([]byte("kafka notes"))
	want := hex.EncodeToString(sum[:])
	if doc.ContentHash != want {
		t.Errorf("ContentHash = %q, want %q", doc.ContentHash, want)
	}
	// The hash comes from the same pass that saved the file: it is intact.
	saved, err := os.ReadFile(filepath.Join(f.dir, filepath.Base(doc.FilePath)))
	if err != nil || string(saved) != "kafka notes" {
		t.Errorf("saved file = %q, %v", saved, err)
	}
}

func TestUpload_OldWordFilesAreRefusedWithAHint(t *testing.T) {
	f := newDocFixture(t, true)
	_, err := uploadBytes(t, f.svc, "A", "kbA", "Contract.DOC", "x")
	if !errors.Is(err, ErrInvalidUpload) || !strings.Contains(err.Error(), "save it as .docx") {
		t.Errorf("err = %v, want a refusal that says what to do", err)
	}
	if files := storedFiles(t, f.dir); len(files) != 0 {
		t.Errorf("stored %v", files)
	}
}

func TestUpload_DuplicateInSameKBIsRejectedAndFileRemoved(t *testing.T) {
	f := newDocFixture(t, true)
	first, err := uploadBytes(t, f.svc, "A", "kbA", "notes.txt", "same bytes")
	if err != nil {
		t.Fatal(err)
	}
	f.waitCalled(t)

	_, err = uploadBytes(t, f.svc, "A", "kbA", "renamed.txt", "same bytes")
	var dup *DuplicateDocumentError
	if !errors.As(err, &dup) {
		t.Fatalf("err = %v, want *DuplicateDocumentError", err)
	}
	if dup.Existing.ID != first.ID || !strings.Contains(dup.Error(), `"notes"`) {
		t.Errorf("duplicate points at %s (%q), want the first upload", dup.Existing.ID, dup.Error())
	}
	if files := storedFiles(t, f.dir); len(files) != 1 {
		t.Errorf("stored files = %v, want only the first upload's file", files)
	}
	f.noCall(t)

	// The same bytes in another knowledge base are accepted.
	if _, err := uploadBytes(t, f.svc, "A", "kbA2", "notes.txt", "same bytes"); err != nil {
		t.Errorf("same file in another KB: %v", err)
	}
}

// Uploading a file again that failed or was paused continues that document:
// nothing it finished (chunks, questions, vectors) is discarded or paid for
// again, and no second document appears.
func TestUpload_AgainResumesAFailedOrPausedCopy(t *testing.T) {
	for _, status := range []models.DocumentStatus{models.DocStatusFailed, models.DocStatusPaused} {
		t.Run(string(status), func(t *testing.T) {
			sum := sha256.Sum256([]byte("retry me"))
			old := mkDoc("old", "A", "kbA", status)
			old.ContentHash = hex.EncodeToString(sum[:])
			old.Stage = models.StageEnriched
			f := newDocFixture(t, true, old)
			oldFile := filepath.Join(f.dir, "old.txt")
			if err := os.WriteFile(oldFile, []byte("retry me"), 0o644); err != nil {
				t.Fatal(err)
			}
			f.docs.docs["old"].FilePath = oldFile

			doc, err := uploadBytes(t, f.svc, "A", "kbA", "retry.txt", "retry me")
			if err != nil {
				t.Fatalf("upload over a %s copy: %v", status, err)
			}
			f.waitCalled(t)

			if doc.ID != "old" || doc.Status != models.DocStatusPending || doc.Stage != models.StageEnriched {
				t.Fatalf("got %s (%s, stage %q), want the old document resumed at its stage", doc.ID, doc.Status, doc.Stage)
			}
			if len(f.docs.docs) != 1 {
				t.Errorf("%d documents, want only the old one", len(f.docs.docs))
			}
			if len(f.chunks.deletedDocs) != 0 {
				t.Errorf("purged chunks of %v: nothing finished may be discarded", f.chunks.deletedDocs)
			}
			if files := storedFiles(t, f.dir); len(files) != 1 || files[0] != "old.txt" {
				t.Errorf("stored files = %v, want only the old document's", files)
			}
		})
	}
}

func TestUpload_LimitsGiveReadableErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{repository.ErrKBDocLimit, "maximum of 100 documents"},
		{repository.ErrUserStorageLimit, "2048 MB storage limit"},
	} {
		f := newDocFixture(t, true)
		f.svc.config.Storage.MaxDocsPerKB = 100
		f.svc.config.Storage.MaxStorageMBPerUser = 2048
		f.docs.limitErr = tc.err

		_, err := uploadBytes(t, f.svc, "A", "kbA", "a.txt", "x")
		if !errors.Is(err, ErrInvalidUpload) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: err = %v, want ErrInvalidUpload mentioning %q", tc.err, err, tc.want)
		}
		if files := storedFiles(t, f.dir); len(files) != 0 {
			t.Errorf("%v: files stored before the limit check: %v", tc.err, files)
		}
		f.noCall(t)
	}
}

func TestCloneChunksRemapsIDsAndLinks(t *testing.T) {
	src := []*models.Chunk{
		{ID: "s0", ChunkIndex: 0, Content: "zero", Metadata: `{"questions":["q"]}`, NextChunkID: "s1", TokenCount: 1},
		{ID: "s1", ChunkIndex: 1, Content: "one", PrevChunkID: "s0", NextChunkID: "s2"},
		{ID: "s2", ChunkIndex: 2, Content: "two", PrevChunkID: "s1"},
	}
	doc := &models.Document{ID: "new-doc", KnowledgeBaseID: "kb2"}

	got, srcOf := cloneChunks(src, doc)

	if len(got) != 3 {
		t.Fatalf("got %d chunks", len(got))
	}
	for i, c := range got {
		if c.ID == src[i].ID || srcOf[c.ID] != src[i].ID {
			t.Errorf("chunk %d: id %s (source %s), want a new ID mapped to %s", i, c.ID, srcOf[c.ID], src[i].ID)
		}
		if c.DocumentID != "new-doc" || c.KnowledgeBaseID != "kb2" {
			t.Errorf("chunk %d belongs to %s/%s", i, c.KnowledgeBaseID, c.DocumentID)
		}
		if c.Content != src[i].Content || c.ChunkIndex != i || c.Metadata != src[i].Metadata {
			t.Errorf("chunk %d content/index/metadata not copied", i)
		}
	}
	if got[0].PrevChunkID != "" || got[0].NextChunkID != got[1].ID ||
		got[1].PrevChunkID != got[0].ID || got[1].NextChunkID != got[2].ID ||
		got[2].PrevChunkID != got[1].ID || got[2].NextChunkID != "" {
		t.Error("prev/next links not remapped to the new IDs")
	}
}

func TestOnlyChunksOfTheCurrentSplitterAreCopied(t *testing.T) {
	now := &models.Chunk{Metadata: fmt.Sprintf(`{"start":0,"end":3,"splitter":%d}`, splitterVersion)}
	if !fromCurrentSplitter([]*models.Chunk{now}) {
		t.Error("current chunks are refused")
	}
	for _, metadata := range []string{`{"start":0,"end":3}`, `{"splitter":1}`, ``} {
		if fromCurrentSplitter([]*models.Chunk{{Metadata: metadata}}) {
			t.Errorf("chunks with metadata %q are copied", metadata)
		}
	}
	if fromCurrentSplitter(nil) {
		t.Error("no chunks are copied")
	}
}

// DocReader writes the version that copying checks.
func TestSplitterVersionMatchesDocReader(t *testing.T) {
	source, err := os.ReadFile("../../docreader/splitter.py")
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("\nSPLITTER_VERSION = %d\n", splitterVersion); !strings.Contains(string(source), want) {
		t.Errorf("docreader/splitter.py does not have %q", strings.TrimSpace(want))
	}
}
