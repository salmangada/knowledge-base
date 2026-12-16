package vectorstore

import (
	"context"
	"fmt"
	"log"

	pb "github.com/qdrant/go-client/qdrant"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type VectorPoint struct {
	ID              string
	Vector          []float32
	Content         string
	DocumentID      string
	KnowledgeBaseID string
	ChunkID         string
	ChunkIndex      int
	Metadata        string
}

type SearchResult struct {
	ID              string  `json:"id"`
	Content         string  `json:"content"`
	Score           float64 `json:"score"`
	OriginalScore   float64 `json:"original_score"`
	DocumentID      string  `json:"document_id"`
	KnowledgeBaseID string  `json:"knowledge_base_id"`
	ChunkID         string  `json:"chunk_id"`
	ChunkIndex      int     `json:"chunk_index"`
	MatchType       string  `json:"match_type"`
	Metadata        string  `json:"metadata,omitempty"`
}

type QdrantStore struct {
	conn           *grpc.ClientConn
	pointsClient   pb.PointsClient
	collectClient  pb.CollectionsClient
	collectionName string
}

func NewQdrantStore(host string, port int, collection string) (*QdrantStore, error) {
	addr := fmt.Sprintf("%s:%d", host, port)
	conn, err := grpc.Dial(addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(100*1024*1024)),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to qdrant at %s: %w", addr, err)
	}

	return &QdrantStore{
		conn:           conn,
		pointsClient:   pb.NewPointsClient(conn),
		collectClient:  pb.NewCollectionsClient(conn),
		collectionName: collection,
	}, nil
}

func (q *QdrantStore) EnsureCollection(ctx context.Context, dimension int) error {
	name := fmt.Sprintf("%s_%d", q.collectionName, dimension)

	_, err := q.collectClient.Get(ctx, &pb.GetCollectionInfoRequest{
		CollectionName: name,
	})
	if err == nil {
		return nil // Collection exists
	}

	dist := pb.Distance_Cosine
	size := uint64(dimension)
	_, err = q.collectClient.Create(ctx, &pb.CreateCollection{
		CollectionName: name,
		VectorsConfig: &pb.VectorsConfig{
			Config: &pb.VectorsConfig_Params{
				Params: &pb.VectorParams{
					Size:     size,
					Distance: dist,
				},
			},
		},
	})
	if err != nil {
		return fmt.Errorf("failed to create collection %s: %w", name, err)
	}

	log.Printf("Created qdrant collection: %s (dimension=%d)", name, dimension)
	return nil
}

func (q *QdrantStore) Upsert(ctx context.Context, dimension int, points []*VectorPoint) error {
	if len(points) == 0 {
		return nil
	}

	name := fmt.Sprintf("%s_%d", q.collectionName, dimension)
	pbPoints := make([]*pb.PointStruct, 0, len(points))

	for _, p := range points {
		payload := map[string]*pb.Value{
			"content":           {Kind: &pb.Value_StringValue{StringValue: p.Content}},
			"document_id":       {Kind: &pb.Value_StringValue{StringValue: p.DocumentID}},
			"knowledge_base_id": {Kind: &pb.Value_StringValue{StringValue: p.KnowledgeBaseID}},
			"chunk_id":          {Kind: &pb.Value_StringValue{StringValue: p.ChunkID}},
			"chunk_index":       {Kind: &pb.Value_IntegerValue{IntegerValue: int64(p.ChunkIndex)}},
		}
		if p.Metadata != "" {
			payload["metadata"] = &pb.Value{Kind: &pb.Value_StringValue{StringValue: p.Metadata}}
		}

		pbPoints = append(pbPoints, &pb.PointStruct{
			Id: &pb.PointId{
				PointIdOptions: &pb.PointId_Uuid{Uuid: p.ID},
			},
			Vectors: &pb.Vectors{
				VectorsOptions: &pb.Vectors_Vector{
					Vector: &pb.Vector{Data: p.Vector},
				},
			},
			Payload: payload,
		})
	}

	wait := true
	_, err := q.pointsClient.Upsert(ctx, &pb.UpsertPoints{
		CollectionName: name,
		Wait:           &wait,
		Points:         pbPoints,
	})
	if err != nil {
		return fmt.Errorf("qdrant upsert failed: %w", err)
	}

	return nil
}

func (q *QdrantStore) Search(ctx context.Context, dimension int, queryVector []float32, topK int, threshold float64, kbID string, docIDs ...string) ([]*SearchResult, error) {
	name := fmt.Sprintf("%s_%d", q.collectionName, dimension)

	var mustConditions []*pb.Condition
	if kbID != "" {
		mustConditions = append(mustConditions, &pb.Condition{
			ConditionOneOf: &pb.Condition_Field{
				Field: &pb.FieldCondition{
					Key: "knowledge_base_id",
					Match: &pb.Match{
						MatchValue: &pb.Match_Keyword{Keyword: kbID},
					},
				},
			},
		})
	}

	// Add document ID filter if specified (for candidate-scoped search)
	if len(docIDs) == 1 {
		mustConditions = append(mustConditions, &pb.Condition{
			ConditionOneOf: &pb.Condition_Field{
				Field: &pb.FieldCondition{
					Key: "document_id",
					Match: &pb.Match{
						MatchValue: &pb.Match_Keyword{Keyword: docIDs[0]},
					},
				},
			},
		})
	} else if len(docIDs) > 1 {
		// Multiple doc IDs: use Should clause (OR logic)
		shouldConditions := make([]*pb.Condition, 0, len(docIDs))
		for _, docID := range docIDs {
			shouldConditions = append(shouldConditions, &pb.Condition{
				ConditionOneOf: &pb.Condition_Field{
					Field: &pb.FieldCondition{
						Key: "document_id",
						Match: &pb.Match{
							MatchValue: &pb.Match_Keyword{Keyword: docID},
						},
					},
				},
			})
		}
		mustConditions = append(mustConditions, &pb.Condition{
			ConditionOneOf: &pb.Condition_Filter{
				Filter: &pb.Filter{
					Should: shouldConditions,
				},
			},
		})
	}

	var filter *pb.Filter
	if len(mustConditions) > 0 {
		filter = &pb.Filter{Must: mustConditions}
	}

	limit := uint64(topK)
	scoreThreshold := float32(threshold)
	withPayload := true

	resp, err := q.pointsClient.Search(ctx, &pb.SearchPoints{
		CollectionName: name,
		Vector:         queryVector,
		Limit:          limit,
		ScoreThreshold: &scoreThreshold,
		Filter:         filter,
		WithPayload: &pb.WithPayloadSelector{
			SelectorOptions: &pb.WithPayloadSelector_Enable{Enable: withPayload},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("qdrant search failed: %w", err)
	}

	results := make([]*SearchResult, 0, len(resp.Result))
	for _, r := range resp.Result {
		result := &SearchResult{
			Score:     float64(r.Score),
			MatchType: "vector",
		}

		if id := r.GetId(); id != nil {
			result.ID = id.GetUuid()
		}
		if p := r.GetPayload(); p != nil {
			if v, ok := p["content"]; ok {
				result.Content = v.GetStringValue()
			}
			if v, ok := p["document_id"]; ok {
				result.DocumentID = v.GetStringValue()
			}
			if v, ok := p["knowledge_base_id"]; ok {
				result.KnowledgeBaseID = v.GetStringValue()
			}
			if v, ok := p["chunk_id"]; ok {
				result.ChunkID = v.GetStringValue()
			}
			if v, ok := p["chunk_index"]; ok {
				result.ChunkIndex = int(v.GetIntegerValue())
			}
			if v, ok := p["metadata"]; ok {
				result.Metadata = v.GetStringValue()
			}
		}

		results = append(results, result)
	}

	return results, nil
}

func (q *QdrantStore) DeleteByDocumentID(ctx context.Context, dimension int, docID string) error {
	name := fmt.Sprintf("%s_%d", q.collectionName, dimension)
	wait := true

	_, err := q.pointsClient.Delete(ctx, &pb.DeletePoints{
		CollectionName: name,
		Wait:           &wait,
		Points: &pb.PointsSelector{
			PointsSelectorOneOf: &pb.PointsSelector_Filter{
				Filter: &pb.Filter{
					Must: []*pb.Condition{
						{
							ConditionOneOf: &pb.Condition_Field{
								Field: &pb.FieldCondition{
									Key: "document_id",
									Match: &pb.Match{
										MatchValue: &pb.Match_Keyword{Keyword: docID},
									},
								},
							},
						},
					},
				},
			},
		},
	})
	if err != nil {
		return fmt.Errorf("qdrant delete failed: %w", err)
	}

	return nil
}

func (q *QdrantStore) Close() error {
	if q.conn != nil {
		return q.conn.Close()
	}
	return nil
}
