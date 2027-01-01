package service

import (
	"context"
	"fmt"
	"mime/multipart"
	"strings"

	"github.com/salman/knowledge-base/internal/models"
)

// maxPastedChars caps text pasted into a section.
const maxPastedChars = 500_000

// ownedSection returns ErrKBNotFound unless the Graph section exists and
// belongs to userID.
func (s *DocumentService) ownedSection(ctx context.Context, userID, id string) (place, error) {
	kb, err := ownedPlace(ctx, s.kbRepo, userID, id)
	if err != nil {
		return place{}, err
	}
	if kb == nil || kb.Type != models.KBTypeGraph {
		return place{}, ErrKBNotFound
	}
	return place{id: id, noun: "section", maxDocs: s.config.Storage.MaxDocsPerSection}, nil
}

// UploadToSection adds a file to a Graph section.
func (s *DocumentService) UploadToSection(ctx context.Context, userID, sectionID string, file multipart.File, header *multipart.FileHeader) (*models.Document, error) {
	to, err := s.ownedSection(ctx, userID, sectionID)
	if err != nil {
		return nil, err
	}
	return s.add(ctx, userID, to, newFile{header.Filename, header.Size, header.Header.Get("Content-Type"), file})
}

// AddTextToSection adds pasted text to a Graph section as a text file.
func (s *DocumentService) AddTextToSection(ctx context.Context, userID, sectionID, title, text string) (*models.Document, error) {
	to, err := s.ownedSection(ctx, userID, sectionID)
	if err != nil {
		return nil, err
	}
	title, text = strings.Join(strings.Fields(title), " "), strings.TrimSpace(text)
	switch {
	case title == "" || text == "":
		return nil, fmt.Errorf("%w: give the text a title and some content", ErrInvalidUpload)
	case len([]rune(title)) > 200:
		return nil, fmt.Errorf("%w: the title is too long", ErrInvalidUpload)
	case len([]rune(text)) > maxPastedChars:
		return nil, fmt.Errorf("%w: the text is too long; upload it as a file", ErrInvalidUpload)
	}
	return s.add(ctx, userID, to, newFile{title + ".txt", int64(len(text)), "text/plain; charset=utf-8", strings.NewReader(text)})
}

// ListSectionFiles lists the files of a Graph section.
func (s *DocumentService) ListSectionFiles(ctx context.Context, userID, sectionID string, page, pageSize int) ([]*models.Document, int64, error) {
	if _, err := s.ownedSection(ctx, userID, sectionID); err != nil {
		return nil, 0, err
	}
	return s.docRepo.ListByKnowledgeBase(ctx, sectionID, max(page, 1), pageSize)
}

// DeleteSection deletes a Graph section with its files and what they said.
func (s *DocumentService) DeleteSection(ctx context.Context, userID, sectionID string) error {
	if _, err := s.ownedSection(ctx, userID, sectionID); err != nil {
		return err
	}
	return s.deletePlace(ctx, sectionID)
}

// ReadAgain queues finished files of a section to be read into the graph
// again, and returns how many.
func (s *DocumentService) ReadAgain(ctx context.Context, userID, sectionID string, documentIDs []string) (int, error) {
	if _, err := s.ownedSection(ctx, userID, sectionID); err != nil {
		return 0, err
	}
	readiness, err := s.keys.Readiness(ctx, userID)
	if err != nil {
		return 0, fmt.Errorf("failed to load settings: %w", err)
	}
	if err := readiness.Require(CapModel); err != nil {
		return 0, err
	}
	started := 0
	for _, id := range documentIDs {
		doc, err := s.ownedDoc(ctx, userID, id)
		if err != nil || doc.KnowledgeBaseID != sectionID {
			continue
		}
		ok, err := s.docRepo.RedoAfterEmbedding(ctx, id)
		if err != nil {
			return started, err
		}
		if ok {
			started++
		}
	}
	if started > 0 {
		s.wake()
	}
	return started, nil
}
