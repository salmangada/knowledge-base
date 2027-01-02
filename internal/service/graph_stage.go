package service

// Files of a Graph section use the same queue as other documents. After
// their chunks are embedded they are read into the graph instead of getting
// questions and a summary:
//
//	parse (or copy) → embed → extract → connect → finalize

import (
	"context"
	"errors"
	"fmt"

	"github.com/salman/knowledge-base/internal/graph"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/trace"
)

// graphBuilder is what ingest needs from Graph (*graph.Builder).
type graphBuilder interface {
	Extract(ctx context.Context, job graph.Job) (graph.Extraction, error)
	Connect(ctx context.Context, job graph.Job) (graph.SaveResult, error)
	Forget(ctx context.Context, documentID string) error
	Remove(ctx context.Context, documentID string) error
}

// SetGraph turns on the stages for files of Graph sections.
func (s *DocumentService) SetGraph(g graphBuilder) { s.graph = g }

// inGraph reports whether the document belongs to a Graph section.
func (s *DocumentService) inGraph(ctx context.Context, doc *models.Document) (bool, error) {
	if s.graph == nil {
		return false, nil
	}
	kb, err := s.kbRepo.GetByID(ctx, doc.KnowledgeBaseID)
	if errors.Is(err, repository.ErrNotFound) {
		return false, permanent(errors.New("the place this file was added to is gone"))
	}
	if err != nil {
		return false, err
	}
	return kb.Type == models.KBTypeGraph, nil
}

// graphStages reads an embedded document into the graph.
func (s *DocumentService) graphStages(ctx context.Context, doc *models.Document) error {
	if doc.Stage == models.StageEmbedded {
		if err := s.step(ctx, doc, models.StepExtract, func(ctx context.Context) error {
			return s.extractStage(ctx, doc)
		}); err != nil {
			return err
		}
		if err := s.advance(ctx, doc, models.StageExtracted); err != nil {
			return err
		}
	}
	if doc.Stage == models.StageExtracted {
		if err := s.step(ctx, doc, models.StepConnect, func(ctx context.Context) error {
			return s.connectStage(ctx, doc)
		}); err != nil {
			return err
		}
		return s.advance(ctx, doc, models.StageConnected)
	}
	return nil
}

const noGraphModel = "Finding people, companies and connections needs a model. Add a model key in Settings, then start it."

// GraphModel returns the model that the user in ctx chose, a nil client when
// they have none.
func (s *DocumentService) GraphModel(ctx context.Context) (llm.Client, string) {
	provider, model := applyPreferences(ctx, s.base, "", "")
	client := llm.ResolveContext(ctx, s.base, provider)
	if client != nil && model == "" {
		_, model = applyPreferences(ctx, s.base, string(client.Provider()), "")
	}
	return client, model
}

// graphJob gathers what reading the document needs.
func (s *DocumentService) graphJob(ctx context.Context, doc *models.Document) (graph.Job, error) {
	client, model := s.GraphModel(ctx)
	if client == nil {
		return graph.Job{}, &pauseError{reason: noGraphModel, needsKey: true}
	}
	chunks, err := s.chunkRepo.ListByDocumentID(ctx, doc.ID)
	if err != nil {
		return graph.Job{}, fmt.Errorf("failed to load chunks: %w", err)
	}
	noteStep(ctx, "provider", string(client.Provider()))
	if model != "" {
		noteStep(ctx, "model", model)
	}
	return graph.Job{DocumentID: doc.ID, SectionID: doc.KnowledgeBaseID, Title: doc.Title, Chunks: chunks,
		Client: patientClient{client}, Model: model, Approved: doc.CostApproved}, nil
}

func (s *DocumentService) extractStage(ctx context.Context, doc *models.Document) error {
	job, err := s.graphJob(ctx, doc)
	if err != nil {
		return err
	}
	found, err := s.graph.Extract(ctx, job)
	if err != nil {
		return graphError(ctx, err)
	}
	noteStep(ctx, "things", len(found.Entities))
	noteStep(ctx, "connections", len(found.Facts))
	if len(found.Dropped) > 0 {
		noteStep(ctx, "left_out", found.Dropped)
	}
	trace.Logf(ctx, "Read %d things and %d connections from %s", len(found.Entities), len(found.Facts), doc.FileName)
	return nil
}

func (s *DocumentService) connectStage(ctx context.Context, doc *models.Document) error {
	job, err := s.graphJob(ctx, doc)
	if err != nil {
		return err
	}
	saved, err := s.graph.Connect(ctx, job)
	if err != nil {
		return graphError(ctx, err)
	}
	noteStep(ctx, "things", saved.Entities)
	noteStep(ctx, "connections", saved.Facts)
	noteStep(ctx, "new", saved.New)
	if saved.Questions > 0 {
		noteStep(ctx, "questions", saved.Questions)
	}
	return nil
}

// graphError words a failure for the owner and decides whether to try again.
func graphError(ctx context.Context, err error) error {
	var ask *graph.NeedsApproval
	switch {
	case errors.As(err, &ask):
		noteStep(ctx, "estimated_calls", ask.Calls)
		return &pauseError{reason: fmt.Sprintf(
			repository.CostPause+"reading this file into Graph: it is long and needs about %d model calls. Resume to go ahead.", ask.Calls)}
	case isQuotaError(err):
		return permanent(fmt.Errorf("the model provider says your quota is used up: %w", err))
	}
	return err
}

// patientClient waits and asks again when the provider is busy.
type patientClient struct{ llm.Client }

func (c patientClient) Chat(ctx context.Context, messages []llm.Message, opts llm.Options) (string, error) {
	return chatWithRetry(ctx, c.Client, messages, opts)
}
