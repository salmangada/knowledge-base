package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/salman/knowledge-base/internal/service/websearch"
)

// SearchCatalog lists every search engine with whether this user can use it.
func (s *SettingsService) SearchCatalog(ctx context.Context, userID string) ([]websearch.Availability, error) {
	settings, err := s.repo.GetByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}
	return websearch.Catalog(s.decryptedSearchKeys(settings), s.cfg.Research.SearXNGURL), nil
}

var searchNames = map[string]string{"tavily": "Tavily", "serpapi": "SerpAPI", "brave": "Brave"}

// ErrUnknownTestTarget is returned by TestKey for a target it does not know.
var ErrUnknownTestTarget = errors.New("unknown test target")

// TestKey checks a key against its provider. The unsaved key is used when
// given, else the saved one. The returned message is short and never carries
// provider text or the key. A search test spends one query of the user's quota.
func (s *SettingsService) TestKey(ctx context.Context, userID, target string, apiKey *string) (bool, string, error) {
	if target != "embedding" && !isSearchEngine(target) {
		return false, "", ErrUnknownTestTarget
	}
	settings, err := s.repo.GetByUserID(ctx, userID)
	if err != nil {
		return false, "", err
	}

	key := ""
	if apiKey != nil {
		key = strings.TrimSpace(*apiKey)
	} else if target == "embedding" {
		key = s.decryptedEmbeddingKey(settings)
	} else {
		key = s.decryptedSearchKeys(settings)[target]
	}

	if target == "embedding" {
		return s.testEmbedding(ctx, key)
	}
	return s.testSearch(ctx, target, key)
}

func (s *SettingsService) testEmbedding(ctx context.Context, key string) (bool, string, error) {
	if key == "" && s.emb.NeedsKey {
		return false, ErrNeedEmbeddingKey.Error(), nil
	}
	if s.embedder == nil {
		return false, "Embedding test is unavailable", nil
	}
	ctx, cancel := context.WithTimeout(WithEmbeddingKey(ctx, key), 20*time.Second)
	defer cancel()
	vec, err := s.embedder.Embed(ctx, "test")
	var se *EmbeddingStatusError
	switch {
	case errors.Is(err, ErrEmbeddingKeyRejected):
		return false, ErrEmbeddingKeyRejected.Error(), nil
	case errors.As(err, &se) && (se.Status == http.StatusBadRequest || se.Status == http.StatusNotFound):
		// The key works but cannot use the configured model.
		return false, fmt.Sprintf("This key can't use %s", s.emb.Model), nil
	case err != nil:
		return false, "Couldn't reach the embedding provider", nil
	case len(vec) != s.emb.Dimension:
		return false, "Wrong vector size", nil
	}
	return true, "", nil
}

func (s *SettingsService) testSearch(ctx context.Context, target, key string) (bool, string, error) {
	name := searchNames[target]
	if key == "" {
		return false, ErrNeedSearchKey.Error(), nil
	}
	p := s.newSearch(target, key)
	if p == nil {
		return false, "Search test is unavailable", nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if _, err := p.Search(ctx, "test", websearch.Options{MaxResults: 1}); err != nil {
		var se *websearch.StatusError
		switch {
		case errors.As(err, &se) && (se.Status == http.StatusTooManyRequests || se.Status >= 500):
			return false, name + " is unavailable, try again", nil
		case errors.As(err, &se):
			return false, name + " rejected this key", nil
		}
		return false, "Couldn't reach " + name, nil
	}
	return true, "", nil
}
