package repository

import (
	"context"
	"errors"
	"testing"

	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/testdb"
	"github.com/salman/knowledge-base/migrations"
)

// Sections share a table with knowledge bases but never show up among them.
func TestGraphSections_AreNotKnowledgeBases(t *testing.T) {
	ctx, db := context.Background(), testdb.New(t)
	repo := NewKnowledgeBaseRepository(db)
	db.MustExec(`INSERT INTO knowledge_bases (id, user_id, name, type) VALUES ('kb', 'u1', 'Docs', 'general'), ('sec', 'u1', 'Resumes', 'graph')`)
	list, err := repo.ListByUserID(ctx, "u1")
	if err != nil || len(list) != 1 || list[0].ID != "kb" {
		t.Fatalf("list %+v, %v", list, err)
	}
	ids, err := repo.ListAllIDs(ctx)
	if err != nil || len(ids) != 1 || ids[0] != "kb" {
		t.Fatalf("ids %v, %v", ids, err)
	}
	// Editing one cannot turn it into the other.
	if err := repo.Update(ctx, &models.KnowledgeBase{ID: "kb", UserID: "u1", Name: "New", Type: models.KBTypeGraph}); err != nil {
		t.Fatal(err)
	}
	if kb, err := repo.GetByID(ctx, "kb"); err != nil || kb.Type != models.KBTypeGeneral || kb.Name != "New" {
		t.Fatalf("kb %+v, %v", kb, err)
	}
}

func TestMigration22_ResumeKnowledgeBasesBecomeNormalOnes(t *testing.T) {
	db := testdb.New(t)
	db.MustExec(`INSERT INTO knowledge_bases (id, user_id, name, type) VALUES ('old', 'u1', 'CVs', 'resume'), ('sec', 'u1', 'Resumes', 'graph')`)
	db.MustExec(`INSERT INTO documents (id, knowledge_base_id, user_id, title, file_name, file_type, file_size, status) VALUES ('d', 'old', 'u1', 'a', 'a.pdf', 'pdf', 1, 'ready')`)
	up, err := migrations.UpFS.ReadFile("000022_graph.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	db.MustExec(string(up)) // runs at every start
	var types []string
	if err := db.Select(&types, `SELECT type FROM knowledge_bases ORDER BY id`); err != nil || types[0] != "general" || types[1] != "graph" {
		t.Fatalf("types %v, %v", types, err)
	}
	var left bool
	if err := db.Get(&left, `SELECT EXISTS (SELECT 1 FROM documents WHERE id = 'd') AND to_regclass('resume_profiles') IS NULL`); err != nil || !left {
		t.Fatalf("files stay and the old table goes: %v, %v", left, err)
	}
}

// Graph files have no generated questions, so a knowledge base does not copy
// from them; a section may copy from both.
func TestFindReadyCopy_AcrossGraph(t *testing.T) {
	ctx, db := context.Background(), testdb.New(t)
	repo := NewDocumentRepository(db)
	db.MustExec(`INSERT INTO knowledge_bases (id, user_id, name, type) VALUES ('kb', 'u1', 'Docs', 'general'), ('sec', 'u1', 'Resumes', 'graph')`)
	add := func(kb string, status models.DocumentStatus) *models.Document {
		d := hashedDoc("u1", kb, "h1", 10)
		d.Status = status
		if err := repo.Create(ctx, d); err != nil {
			t.Fatal(err)
		}
		db.MustExec(`UPDATE documents SET embedding_model = 'm' WHERE id = $1`, d.ID)
		return d
	}
	inGraph := add("sec", models.DocStatusReady)
	db.MustExec(`INSERT INTO knowledge_bases (id, user_id, name, type) VALUES ('kb2', 'u1', 'More', 'general'), ('sec2', 'u1', 'Other', 'graph')`)
	newInKB, newInGraph := add("kb2", models.DocStatusPending), add("sec2", models.DocStatusPending)
	if d, err := repo.FindReadyCopy(ctx, "u1", "h1", newInKB.ID, "m"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a knowledge base copied from Graph: %+v, %v", d, err)
	}
	if d, err := repo.FindReadyCopy(ctx, "u1", "h1", newInGraph.ID, "m"); err != nil || d.ID != inGraph.ID {
		t.Fatalf("a section copies from a section: %+v, %v", d, err)
	}
	inKB := add("kb", models.DocStatusReady)
	if d, err := repo.FindReadyCopy(ctx, "u1", "h1", newInKB.ID, "m"); err != nil || d.ID != inKB.ID {
		t.Fatalf("a knowledge base copies from another: %+v, %v", d, err)
	}
}
