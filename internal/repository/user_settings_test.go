package repository

import (
	"context"
	"testing"

	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/migrations"
)

// TestUserSettings_RoundTripsEmbeddingAndSearchKeys pins that every saved key
// survives a save and reload. Fake repositories cannot catch a field the real
// one forgets to write.
func TestUserSettings_RoundTripsEmbeddingAndSearchKeys(t *testing.T) {
	db := newDocTestDB(t)
	sqlBytes, err := migrations.UpFS.ReadFile("000004_add_user_settings.up.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	if _, err := db.Exec(string(sqlBytes)); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	repo := NewUserSettingsRepository(db)
	ctx := context.Background()

	in := models.NewUserSettings("u1")
	in.DefaultProvider = "openai"
	in.DefaultModel = "gpt-4o-mini"
	in.Providers["openai"] = models.ProviderSettings{APIKey: "enc-model"}
	in.Embedding = models.EmbeddingSettings{APIKey: "enc-embed"}
	in.Search = map[string]models.SearchSettings{"tavily": {APIKey: "enc-tavily"}}
	if err := repo.Upsert(ctx, in); err != nil {
		t.Fatal(err)
	}

	got, err := repo.GetByUserID(ctx, "u1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Embedding.APIKey != "enc-embed" {
		t.Errorf("embedding key = %q, want enc-embed", got.Embedding.APIKey)
	}
	if got.Search["tavily"].APIKey != "enc-tavily" {
		t.Errorf("tavily key = %q, want enc-tavily", got.Search["tavily"].APIKey)
	}
	if got.Providers["openai"].APIKey != "enc-model" || got.DefaultProvider != "openai" || got.DefaultModel != "gpt-4o-mini" {
		t.Errorf("model settings lost: %+v", got)
	}

	// Removing a key (saved as "") must persist too.
	got.Embedding.APIKey = ""
	if err := repo.Upsert(ctx, got); err != nil {
		t.Fatal(err)
	}
	again, err := repo.GetByUserID(ctx, "u1")
	if err != nil {
		t.Fatal(err)
	}
	if again.Embedding.APIKey != "" || again.Search["tavily"].APIKey != "enc-tavily" {
		t.Errorf("after removing embedding key: embedding=%q tavily=%q", again.Embedding.APIKey, again.Search["tavily"].APIKey)
	}
}
