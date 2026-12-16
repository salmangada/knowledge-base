package vectorstore

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"strings"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
)

// sanitizeLabel replaces hyphens with underscores for valid Neo4j labels
func sanitizeLabel(kbID string) string {
	return "Entity_" + strings.ReplaceAll(kbID, "-", "_")
}

var validRelType = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// sanitizeRelationType ensures a relation type is a valid Neo4j relationship name
func sanitizeRelationType(relType string) string {
	r := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(relType), " ", "_"))
	if !validRelType.MatchString(r) {
		return "RELATES_TO"
	}
	return r
}

type EntityRelation struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Relation string `json:"relation"`
}

type GraphEntity struct {
	Name        string           `json:"name"`
	Type        string           `json:"type"`
	Description string           `json:"description"`
	DocumentID  string           `json:"document_id"`
	ChunkIDs    []string         `json:"chunk_ids"`
	Relations   []EntityRelation `json:"relations,omitempty"`
}

type GraphRelation struct {
	SourceName  string `json:"source_name"`
	TargetName  string `json:"target_name"`
	Relation    string `json:"relation"`
	Description string `json:"description"`
}

type Neo4jStore struct {
	driver neo4j.DriverWithContext
}

func NewNeo4jStore(uri, username, password string) (*Neo4jStore, error) {
	driver, err := neo4j.NewDriverWithContext(uri, neo4j.BasicAuth(username, password, ""))
	if err != nil {
		return nil, fmt.Errorf("failed to create neo4j driver: %w", err)
	}

	ctx := context.Background()
	if err := driver.VerifyConnectivity(ctx); err != nil {
		return nil, fmt.Errorf("failed to verify neo4j connectivity: %w", err)
	}

	log.Println("Neo4j connected successfully")
	return &Neo4jStore{driver: driver}, nil
}

func (n *Neo4jStore) AddEntities(ctx context.Context, kbID string, entities []*GraphEntity) error {
	session := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer session.Close(ctx)

	label := sanitizeLabel(kbID)

	_, err := session.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (interface{}, error) {
		for _, entity := range entities {
			query := fmt.Sprintf(`
				MERGE (e:%s {name: $name})
				SET e.type = $type,
				    e.description = $description,
				    e.document_id = $document_id,
				    e.chunk_ids = $chunk_ids
			`, label)

			_, err := tx.Run(ctx, query, map[string]interface{}{
				"name":        entity.Name,
				"type":        entity.Type,
				"description": entity.Description,
				"document_id": entity.DocumentID,
				"chunk_ids":   entity.ChunkIDs,
			})
			if err != nil {
				return nil, err
			}
		}
		return nil, nil
	})

	return err
}

func (n *Neo4jStore) AddRelations(ctx context.Context, kbID string, relations []*GraphRelation) error {
	session := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer session.Close(ctx)

	label := sanitizeLabel(kbID)

	_, err := session.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (interface{}, error) {
		for _, rel := range relations {
			query := fmt.Sprintf(`
				MATCH (a:%s {name: $source})
				MATCH (b:%s {name: $target})
				MERGE (a)-[r:RELATES_TO {type: $rel_type}]->(b)
				SET r.description = $description
			`, label, label)

			_, err := tx.Run(ctx, query, map[string]interface{}{
				"source":      rel.SourceName,
				"target":      rel.TargetName,
				"rel_type":    rel.Relation,
				"description": rel.Description,
			})
			if err != nil {
				return nil, err
			}
		}
		return nil, nil
	})

	return err
}

// AddTypedRelations creates relationships using the actual relation name as the Neo4j relationship type
// (e.g., HAS_SKILL, WORKED_AT) instead of the generic RELATES_TO used by AddRelations.
func (n *Neo4jStore) AddTypedRelations(ctx context.Context, kbID string, relations []*GraphRelation) error {
	session := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer session.Close(ctx)

	label := sanitizeLabel(kbID)

	_, err := session.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (interface{}, error) {
		for _, rel := range relations {
			relType := sanitizeRelationType(rel.Relation)
			query := fmt.Sprintf(`
				MATCH (a:%s {name: $source})
				MATCH (b:%s {name: $target})
				MERGE (a)-[r:%s]->(b)
				SET r.description = $description
			`, label, label, relType)

			_, err := tx.Run(ctx, query, map[string]interface{}{
				"source":      rel.SourceName,
				"target":      rel.TargetName,
				"description": rel.Description,
			})
			if err != nil {
				return nil, err
			}
		}
		return nil, nil
	})

	return err
}

func (n *Neo4jStore) SearchEntities(ctx context.Context, kbID string, entityNames []string, limit int) ([]*GraphEntity, error) {
	session := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead})
	defer session.Close(ctx)

	label := sanitizeLabel(kbID)

	result, err := session.ExecuteRead(ctx, func(tx neo4j.ManagedTransaction) (interface{}, error) {
		// Match any relationship type (RELATES_TO, HAS_SKILL, WORKED_AT, etc.)
		query := fmt.Sprintf(`
			MATCH (e:%s)
			WHERE e.name IN $names
			OPTIONAL MATCH (e)-[r]-(related:%s)
			RETURN e.name AS name, e.type AS type, e.description AS description,
			       e.document_id AS document_id, e.chunk_ids AS chunk_ids,
			       collect(DISTINCT {name: related.name, type: related.type, relation: type(r)}) AS relations
			LIMIT $limit
		`, label, label)

		records, err := tx.Run(ctx, query, map[string]interface{}{
			"names": entityNames,
			"limit": limit,
		})
		if err != nil {
			return nil, err
		}

		var entities []*GraphEntity
		for records.Next(ctx) {
			record := records.Record()
			name, _ := record.Get("name")
			entityType, _ := record.Get("type")
			description, _ := record.Get("description")
			documentID, _ := record.Get("document_id")
			chunkIDs, _ := record.Get("chunk_ids")
			relations, _ := record.Get("relations")

			entity := &GraphEntity{
				Name:        fmt.Sprintf("%v", name),
				Type:        fmt.Sprintf("%v", entityType),
				Description: fmt.Sprintf("%v", description),
				DocumentID:  fmt.Sprintf("%v", documentID),
			}

			if ids, ok := chunkIDs.([]interface{}); ok {
				for _, id := range ids {
					entity.ChunkIDs = append(entity.ChunkIDs, fmt.Sprintf("%v", id))
				}
			}

			// Parse relations from the collected map results
			if rels, ok := relations.([]interface{}); ok {
				for _, rel := range rels {
					if relMap, ok := rel.(map[string]interface{}); ok {
						relName := fmt.Sprintf("%v", relMap["name"])
						relType := fmt.Sprintf("%v", relMap["type"])
						relRelation := fmt.Sprintf("%v", relMap["relation"])
						// Skip empty relations (from OPTIONAL MATCH with no results)
						if relName != "<nil>" && relName != "" {
							entity.Relations = append(entity.Relations, EntityRelation{
								Name:     relName,
								Type:     relType,
								Relation: relRelation,
							})
						}
					}
				}
			}

			entities = append(entities, entity)
		}

		return entities, nil
	})

	if err != nil {
		return nil, fmt.Errorf("neo4j search failed: %w", err)
	}

	return result.([]*GraphEntity), nil
}

func (n *Neo4jStore) DeleteByDocumentID(ctx context.Context, kbID string, docID string) error {
	session := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer session.Close(ctx)

	label := sanitizeLabel(kbID)

	_, err := session.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (interface{}, error) {
		query := fmt.Sprintf(`MATCH (e:%s {document_id: $doc_id}) DETACH DELETE e`, label)
		_, err := tx.Run(ctx, query, map[string]interface{}{
			"doc_id": docID,
		})
		return nil, err
	})

	return err
}

func (n *Neo4jStore) DeleteByKnowledgeBase(ctx context.Context, kbID string) error {
	session := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer session.Close(ctx)

	label := sanitizeLabel(kbID)

	_, err := session.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (interface{}, error) {
		query := fmt.Sprintf(`MATCH (e:%s) DETACH DELETE e`, label)
		_, err := tx.Run(ctx, query, nil)
		return nil, err
	})

	return err
}

func (n *Neo4jStore) Close(ctx context.Context) error {
	return n.driver.Close(ctx)
}
