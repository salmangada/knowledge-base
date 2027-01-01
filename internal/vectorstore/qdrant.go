package vectorstore

import (
	"context"
	"fmt"
	"log"

	pb "github.com/qdrant/go-client/qdrant"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

// VectorPoint is one chunk's vector. The chunk text and metadata live only in
// Postgres; the payload carries just the IDs that search filters on and needs
// to look the chunk up again.
type VectorPoint struct {
	ID              string
	Vector          []float32
	DocumentID      string
	KnowledgeBaseID string
	ChunkID         string
	ChunkIndex      int
}

// payloadFields are the payload keys written for each point and read back by
// Search. Points written before the text moved to Postgres may also carry
// "content" and "metadata"; Search never requests them.
var payloadFields = []string{"chunk_id", "document_id", "knowledge_base_id", "chunk_index"}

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
	// Hit is the matching chunk's text when Content also has its neighbours.
	Hit string `json:"-"`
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
	if status.Code(err) == codes.AlreadyExists {
		return nil // another worker created it at the same moment
	}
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
			"document_id":       {Kind: &pb.Value_StringValue{StringValue: p.DocumentID}},
			"knowledge_base_id": {Kind: &pb.Value_StringValue{StringValue: p.KnowledgeBaseID}},
			"chunk_id":          {Kind: &pb.Value_StringValue{StringValue: p.ChunkID}},
			"chunk_index":       {Kind: &pb.Value_IntegerValue{IntegerValue: int64(p.ChunkIndex)}},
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

	resp, err := q.pointsClient.Search(ctx, &pb.SearchPoints{
		CollectionName: name,
		Vector:         queryVector,
		Limit:          limit,
		ScoreThreshold: &scoreThreshold,
		Filter:         filter,
		WithPayload: &pb.WithPayloadSelector{
			SelectorOptions: &pb.WithPayloadSelector_Include{
				Include: &pb.PayloadIncludeSelector{Fields: payloadFields},
			},
		},
	})
	if status.Code(err) == codes.NotFound {
		return nil, nil // no collection yet: nothing was indexed
	}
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
		// Content and Metadata stay empty: the caller fills them from Postgres.
		if p := r.GetPayload(); p != nil {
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
		}

		results = append(results, result)
	}

	return results, nil
}

// GetVectors returns the stored vectors of the given point IDs, keyed by ID.
// IDs without a point are absent from the map.
func (q *QdrantStore) GetVectors(ctx context.Context, dimension int, ids []string) (map[string][]float32, error) {
	name := fmt.Sprintf("%s_%d", q.collectionName, dimension)
	out := make(map[string][]float32, len(ids))
	const batch = 256
	for start := 0; start < len(ids); start += batch {
		end := min(start+batch, len(ids))
		pointIDs := make([]*pb.PointId, 0, end-start)
		for _, id := range ids[start:end] {
			pointIDs = append(pointIDs, &pb.PointId{PointIdOptions: &pb.PointId_Uuid{Uuid: id}})
		}
		resp, err := q.pointsClient.Get(ctx, &pb.GetPoints{
			CollectionName: name,
			Ids:            pointIDs,
			WithPayload:    &pb.WithPayloadSelector{SelectorOptions: &pb.WithPayloadSelector_Enable{Enable: false}},
			WithVectors:    &pb.WithVectorsSelector{SelectorOptions: &pb.WithVectorsSelector_Enable{Enable: true}},
		})
		if err != nil {
			return nil, fmt.Errorf("qdrant get points failed: %w", err)
		}
		for _, p := range resp.GetResult() {
			v := p.GetVectors().GetVector()
			data := v.GetDense().GetData()
			if len(data) == 0 {
				data = v.GetData() //nolint:staticcheck // older servers fill only this field
			}
			if len(data) > 0 {
				out[p.GetId().GetUuid()] = data
			}
		}
	}
	return out, nil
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
