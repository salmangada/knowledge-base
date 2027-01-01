// Command graphrebuild fills the graph database (Neo4j) again from Postgres,
// e.g. after its data was lost. It calls no model.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"

	"github.com/joho/godotenv"
	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/database"
	"github.com/salman/knowledge-base/internal/graph"
	"github.com/salman/knowledge-base/internal/graphdb"
)

func main() {
	godotenv.Load()
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("Config: %v", err)
	}
	db, err := database.InitDB(&cfg.DB)
	if err != nil {
		log.Fatalf("Database: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	client, err := graphdb.New(cfg.Neo4j.URI, cfg.Neo4j.Username, cfg.Neo4j.Password)
	if err != nil {
		log.Fatalf("Neo4j: %v", err)
	}
	defer client.Close(context.Background())
	copied, failed, err := graph.NewSyncer(graph.NewStore(db), graph.NewNeo4jIndex(client)).Rebuild(ctx)
	if err != nil {
		log.Fatalf("Rebuild: %v", err)
	}
	log.Printf("Graph database rebuilt: %d files", copied)
	if failed > 0 {
		log.Fatalf("%d files could not be added; see above", failed)
	}
}
