package graph

import (
	"context"
	"slices"
)

// AllowedSections returns the sections a user may see. It is the only place
// that decides this: today the ones they own; sharing would be added here.
func (s *Store) AllowedSections(ctx context.Context, userID string) ([]string, error) {
	ids := []string{}
	err := s.db.SelectContext(ctx, &ids, `
		SELECT id FROM knowledge_bases WHERE user_id = $1 AND type = 'graph' AND deleted_at IS NULL`, userID)
	return ids, err
}

// Narrow limits the allowed sections to the requested ones. A request can
// only take sections away; an empty one keeps all.
func Narrow(allowed, requested []string) []string {
	if len(requested) == 0 {
		return allowed
	}
	return slices.DeleteFunc(slices.Clone(allowed), func(id string) bool { return !slices.Contains(requested, id) })
}

// Section returns one section the user may see, with its counts.
func (s *Store) Section(ctx context.Context, userID, id string) (Section, error) {
	allowed, err := s.AllowedSections(ctx, userID)
	if err != nil {
		return Section{}, err
	}
	if !slices.Contains(allowed, id) {
		return Section{}, ErrNotFound
	}
	list, err := s.ListSections(ctx, allowed, []string{id})
	if err != nil {
		return Section{}, err
	}
	if len(list) == 0 {
		return Section{}, ErrNotFound
	}
	return list[0], nil
}
