package vectorstore

import (
	"context"
	"net"
	"os"
	"strconv"
	"testing"

	"github.com/google/uuid"
	pb "github.com/qdrant/go-client/qdrant"
)

// newTestQdrant connects to TEST_QDRANT_ADDR (host:grpc-port) with a
// throwaway collection prefix, and skips when the variable is unset.
func newTestQdrant(t *testing.T) *QdrantStore {
	t.Helper()
	addr := os.Getenv("TEST_QDRANT_ADDR")
	if addr == "" {
		t.Skip("TEST_QDRANT_ADDR not set")
	}
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(portStr)
	prefix := "test_" + uuid.NewString()[:8]
	q, err := NewQdrantStore(host, port, prefix)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = q.collectClient.Delete(context.Background(), &pb.DeleteCollection{CollectionName: prefix + "_4"})
		q.Close()
	})
	return q
}

func TestQdrant_PayloadHasNoTextAndVectorsRoundTrip(t *testing.T) {
	q := newTestQdrant(t)
	ctx := context.Background()
	const dim = 4
	if err := q.EnsureCollection(ctx, dim); err != nil {
		t.Fatal(err)
	}

	a, b := uuid.NewString(), uuid.NewString()
	points := []*VectorPoint{
		{ID: a, Vector: []float32{1, 0, 0, 0}, DocumentID: "doc1", KnowledgeBaseID: "kb1", ChunkID: a, ChunkIndex: 0},
		{ID: b, Vector: []float32{0, 1, 0, 0}, DocumentID: "doc1", KnowledgeBaseID: "kb1", ChunkID: b, ChunkIndex: 1},
	}
	if err := q.Upsert(ctx, dim, points); err != nil {
		t.Fatal(err)
	}

	// Search returns IDs only; the text comes from Postgres.
	results, err := q.Search(ctx, dim, []float32{1, 0.5, 0, 0}, 5, 0.1, "kb1")
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || results[0].ChunkID != a || results[0].DocumentID != "doc1" || results[1].ChunkIndex != 1 {
		t.Fatalf("results = %+v", results)
	}
	if results[0].Content != "" || results[0].Metadata != "" {
		t.Errorf("search returned text %q / metadata %q; want none", results[0].Content, results[0].Metadata)
	}

	// The stored payload has exactly the ID fields.
	resp, err := q.pointsClient.Get(ctx, &pb.GetPoints{
		CollectionName: q.collectionName + "_4",
		Ids:            []*pb.PointId{{PointIdOptions: &pb.PointId_Uuid{Uuid: a}}},
		WithPayload:    &pb.WithPayloadSelector{SelectorOptions: &pb.WithPayloadSelector_Enable{Enable: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	payload := resp.GetResult()[0].GetPayload()
	if _, ok := payload["content"]; ok || len(payload) != len(payloadFields) {
		t.Errorf("payload keys = %v, want only %v", keys(payload), payloadFields)
	}

	// GetVectors returns the stored vectors; unknown IDs are absent.
	missing := uuid.NewString()
	vecs, err := q.GetVectors(ctx, dim, []string{a, b, missing})
	if err != nil {
		t.Fatal(err)
	}
	if len(vecs) != 2 || vecs[a][0] != 1 || vecs[b][1] != 1 {
		t.Errorf("GetVectors = %v", vecs)
	}
	if _, ok := vecs[missing]; ok {
		t.Error("vector returned for an unknown ID")
	}
}

func keys(m map[string]*pb.Value) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// The collection is created by the first upload. Until then a search finds
// nothing; it does not fail.
func TestQdrant_SearchBeforeTheFirstUploadFindsNothing(t *testing.T) {
	q := newTestQdrant(t)
	got, err := q.Search(context.Background(), 4, []float32{1, 0, 0, 0}, 5, 0, "kb1")
	if err != nil || len(got) != 0 {
		t.Fatalf("%d results, err %v; want none and no error", len(got), err)
	}
}
