// Command evalgate is the retrieval quality gate CI runs on every change.
//
// It ingests a fixed corpus through the real pipeline (DocReader parse,
// chunking, embeddings, Qdrant and Postgres), asks the golden questions, and
// compares the scores with a committed baseline. It exits 1 when a metric
// drops by more than the baseline's tolerance.
//
//	go run ./cmd/evalgate                    # compare with the baseline
//	go run ./cmd/evalgate -update-baseline   # record a new baseline
//
// It needs Postgres, Qdrant, DocReader and a keyless embedding provider
// (Ollama), configured through the usual DB_*, QDRANT_*, DOCREADER_ADDR and
// EMBEDDING_* variables. It does not read .env, so a local run can't pick up
// your personal provider settings by accident.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"mime/multipart"
	"net/textproto"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/panjf2000/ants/v2"
	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/database"
	"github.com/salman/knowledge-base/internal/evaldata"
	"github.com/salman/knowledge-base/internal/evalgate"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/storage"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

const gateEmail = "evalgate@localhost"

func main() {
	dir := flag.String("dir", "internal/evaldata/gate", "folder with corpus/, golden.json and baseline.json")
	update := flag.Bool("update-baseline", false, "write this run's scores as the new baseline instead of comparing")
	summary := flag.String("summary", os.Getenv("GITHUB_STEP_SUMMARY"), "also append the result as Markdown to this file")
	keep := flag.Bool("keep", false, "keep the eval knowledge base afterwards (to inspect it in the app)")
	timeout := flag.Duration("timeout", 20*time.Minute, "give up if ingestion and evaluation take longer")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	code, err := run(ctx, *dir, *update, *summary, *keep)
	if err != nil {
		log.Printf("eval gate: %v", err)
		os.Exit(2)
	}
	os.Exit(code)
}

func run(ctx context.Context, dir string, update bool, summaryPath string, keep bool) (int, error) {
	cfg, err := config.Load()
	if err != nil {
		return 0, fmt.Errorf("config: %w", err)
	}
	// Only what the gate measures: no graph, no reranker, no chat model (so
	// no generated questions or summaries), files on a throwaway disk folder.
	uploadDir, err := os.MkdirTemp("", "evalgate-uploads-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(uploadDir)
	cfg.Storage.Backend = "local"
	cfg.Storage.UploadDir = uploadDir
	cfg.Storage.MaxDocsPerKB, cfg.Storage.MaxStorageMBPerUser = 0, 0
	cfg.Neo4j.Enable = false
	cfg.Reranker.URL = ""

	db, err := database.InitDB(&cfg.DB) // also runs the migrations
	if err != nil {
		return 0, fmt.Errorf("database: %w", err)
	}
	pool, err := ants.NewPool(cfg.Embedding.ConcurrencyPool)
	if err != nil {
		return 0, err
	}
	defer pool.Release()
	qdrant, err := vectorstore.NewQdrantStore(cfg.Qdrant.Host, cfg.Qdrant.Port, cfg.Qdrant.Collection)
	if err != nil {
		return 0, fmt.Errorf("qdrant: %w", err)
	}
	defer qdrant.Close()

	embCfg := evalgate.EmbeddingConfig(cfg, pool)
	if embCfg.NeedsKey {
		return 0, fmt.Errorf("embedding provider %q needs an API key; the gate runs on a keyless provider (EMBEDDING_PROVIDER=ollama)", embCfg.ProviderName)
	}
	model := evalgate.ModelName(embCfg)
	log.Printf("Embedding model: %s", model)
	embeddingSvc := service.NewEmbeddingService(embCfg)

	userRepo := repository.NewUserRepository(db)
	kbRepo := repository.NewKnowledgeBaseRepository(db)
	docRepo := repository.NewDocumentRepository(db)
	chunkRepo := repository.NewChunkRepository(db)
	profileRepo := repository.NewResumeProfileRepository(db)
	settingsSvc := service.NewSettingsService(repository.NewUserSettingsRepository(db), cfg, embeddingSvc.Info())
	settingsSvc.SetEmbedder(embeddingSvc)
	noModels := map[llm.Provider]llm.Client{}
	docSvc := service.NewDocumentService(docRepo, chunkRepo, kbRepo, profileRepo, service.NewDocReaderClient(cfg.DocReader.Addr, time.Duration(cfg.DocReader.ParseTimeoutMinutes)*time.Minute), embeddingSvc, qdrant, nil, noModels, settingsSvc, cfg)
	docSvc.SetStorage(storageFor(cfg))
	searchSvc := service.NewSearchService(embeddingSvc, qdrant, nil, chunkRepo, profileRepo, cfg)

	userID, err := gateUser(ctx, userRepo)
	if err != nil {
		return 0, err
	}
	// Start from nothing: an earlier run's documents would otherwise be
	// copied by duplicate detection instead of going through chunking again.
	old, err := kbRepo.ListByUserID(ctx, userID)
	if err != nil {
		return 0, err
	}
	for _, kb := range old {
		if err := docSvc.DeleteKnowledgeBase(ctx, userID, kb.ID); err != nil {
			return 0, fmt.Errorf("removing an earlier eval knowledge base: %w", err)
		}
	}
	kb := &models.KnowledgeBase{ID: uuid.NewString(), UserID: userID, Name: "Eval gate", Description: "Created by cmd/evalgate", Type: "general"}
	if err := kbRepo.Create(ctx, kb); err != nil {
		return 0, err
	}
	if !keep {
		defer func() {
			if err := docSvc.DeleteKnowledgeBase(context.Background(), userID, kb.ID); err != nil {
				log.Printf("Warning: could not remove the eval knowledge base: %v", err)
			}
		}()
	}

	stopIngest := docSvc.StartIngest(service.IngestOptions{Workers: 2})
	defer stopIngest()
	started := time.Now()
	if err := ingest(ctx, docSvc, docRepo, userID, kb.ID, filepath.Join(dir, "corpus")); err != nil {
		return 0, err
	}
	log.Printf("Ingested the corpus in %s", time.Since(started).Round(time.Second))

	dataset, err := loadDataset(filepath.Join(dir, "golden.json"), kb.ID)
	if err != nil {
		return 0, err
	}
	report, err := service.RunEval(ctx, searchSvc, nil, dataset, 5, []string{kb.ID})
	if err != nil {
		return 0, fmt.Errorf("eval: %w", err)
	}
	chatSvc := service.NewChatService(searchSvc, nil, noModels, nil, nil, chunkRepo, docRepo, kbRepo, profileRepo, cfg)
	if err := chatSvc.ScoreContext(ctx, dataset, nil, report); err != nil {
		return 0, fmt.Errorf("scoring the context: %w", err)
	}
	if err := chatSvc.ScoreDepth(ctx, dataset, nil, report); err != nil {
		return 0, fmt.Errorf("scoring deeper searches: %w", err)
	}
	datasetName := fmt.Sprintf("golden.json (%d questions)", len(dataset.Queries))

	baselinePath := filepath.Join(dir, "baseline.json")
	existing, haveBaseline, err := evalgate.LoadBaseline(baselinePath)
	if err != nil {
		return 0, err
	}
	if update {
		tol := evalgate.DefaultTolerance()
		if haveBaseline && existing.Tolerance != (evalgate.Tolerance{}) {
			tol = existing.Tolerance
			if existing.Context == nil { // made before the context was scored
				tol.ContextHits = evalgate.DefaultTolerance().ContextHits
			}
		}
		b := evalgate.NewBaseline(*report, datasetName, model, tol, time.Now())
		if err := b.Save(baselinePath); err != nil {
			return 0, err
		}
		m := report.Retrieval
		fmt.Printf("Baseline written to %s: MRR %.3f, nDCG@5 %.3f, MAP %.3f, Hit@1 %d/%d, Hit@5 %d/%d, context hit %d/%d\n",
			baselinePath, m.MRR, m.NDCGAt5, m.MAP, m.HitAt1, m.Evaluated, m.HitAt5, m.Evaluated, report.Context.Hits, report.Context.Evaluated)
		return 0, nil
	}
	if !haveBaseline {
		return 0, fmt.Errorf("no baseline at %s; run `make eval-baseline` first", baselinePath)
	}

	verdict := evalgate.Compare(existing, *report, model)
	md := verdict.Markdown()
	fmt.Println(md)
	if summaryPath != "" {
		if f, err := os.OpenFile(summaryPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			fmt.Fprintln(f, md)
			f.Close()
		}
	}
	if !verdict.Pass {
		return 1, nil
	}
	return 0, nil
}

// gateUser returns the dedicated eval user, creating it on first use. It has
// no usable password, so nobody can sign in as it.
func gateUser(ctx context.Context, users repository.UserRepository) (string, error) {
	if u, err := users.GetByEmail(ctx, gateEmail); err == nil && u != nil {
		return u.ID, nil
	}
	u := &models.User{ID: uuid.NewString(), Email: gateEmail, Password: "!", Name: "Eval gate"}
	if err := users.Create(ctx, u); err != nil {
		return "", fmt.Errorf("creating the eval user: %w", err)
	}
	return u.ID, nil
}

// ingest uploads every file in dir and waits until all are ready.
func ingest(ctx context.Context, docSvc *service.DocumentService, docRepo repository.DocumentRepository, userID, kbID, dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("corpus: %w", err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return fmt.Errorf("corpus %s is empty", dir)
	}
	for _, name := range names {
		if err := upload(ctx, docSvc, userID, kbID, filepath.Join(dir, name)); err != nil {
			return fmt.Errorf("uploading %s: %w", name, err)
		}
	}

	for {
		docs, err := docRepo.ListAllByKnowledgeBase(ctx, kbID)
		if err != nil {
			return err
		}
		ready := 0
		for _, d := range docs {
			switch d.Status {
			case models.DocStatusReady:
				ready++
			case models.DocStatusFailed:
				return fmt.Errorf("%s failed to process: %s", d.FileName, d.ErrorMessage)
			case models.DocStatusAwaitingKey:
				return fmt.Errorf("%s is waiting for an embedding key", d.FileName)
			}
		}
		if ready == len(names) {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("ingestion did not finish in time (%d of %d ready): %w", ready, len(names), ctx.Err())
		case <-time.After(2 * time.Second):
		}
	}
}

func upload(ctx context.Context, docSvc *service.DocumentService, userID, kbID, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	header := &multipart.FileHeader{Filename: filepath.Base(path), Size: st.Size(), Header: textproto.MIMEHeader{}}
	_, err = docSvc.Upload(ctx, userID, kbID, f, header)
	return err
}

// loadDataset reads the golden questions and points them all at the gate's
// knowledge base (the file may carry ids from wherever it was written).
func loadDataset(path, kbID string) (evaldata.Dataset, error) {
	var ds evaldata.Dataset
	data, err := os.ReadFile(path)
	if err != nil {
		return ds, fmt.Errorf("golden set: %w", err)
	}
	if err := json.Unmarshal(data, &ds); err != nil {
		return ds, fmt.Errorf("golden set %s: %w", path, err)
	}
	if len(ds.Queries) == 0 {
		return ds, errors.New("golden set has no questions")
	}
	ds.DefaultKBIDs = []string{kbID}
	for i := range ds.Queries {
		ds.Queries[i].KnowledgeBaseIDs = nil
	}
	return ds, nil
}

// storageFor keeps uploads on local disk, in the throwaway folder.
func storageFor(cfg *config.Config) storage.Store {
	local := storage.Local{Dir: cfg.Storage.UploadDir}
	return storage.Router{Default: local, Local: local}
}
