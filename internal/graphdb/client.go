// Package graphdb is the connection to Neo4j. It knows nothing about what is
// stored; each feature keeps its own queries.
package graphdb

import (
	"context"
	"fmt"
	"time"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
)

// writeTimeout ends a transaction that waits too long, e.g. on a server
// that is going down.
const writeTimeout = time.Minute

type Client struct{ driver neo4j.DriverWithContext }

// New prepares a connection; the server may still be down.
func New(uri, username, password string) (*Client, error) {
	driver, err := neo4j.NewDriverWithContext(uri, neo4j.BasicAuth(username, password, ""))
	if err != nil {
		return nil, err
	}
	return &Client{driver: driver}, nil
}

func (c *Client) Ping(ctx context.Context) error { return c.driver.VerifyConnectivity(ctx) }

func (c *Client) Close(ctx context.Context) error { return c.driver.Close(ctx) }

// Query reads rows, each a map from column to value.
func (c *Client) Query(ctx context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	res, err := neo4j.ExecuteQuery(ctx, c.driver, cypher, params, neo4j.EagerResultTransformer, neo4j.ExecuteQueryWithReadersRouting())
	if err != nil {
		return nil, fmt.Errorf("neo4j: %w", err)
	}
	rows := make([]map[string]any, len(res.Records))
	for i, r := range res.Records {
		rows[i] = r.AsMap()
	}
	return rows, nil
}

// Run executes each statement in its own transaction, as schema changes and
// "IN TRANSACTIONS" need.
func (c *Client) Run(ctx context.Context, params map[string]any, statements ...string) error {
	session := c.driver.NewSession(ctx, neo4j.SessionConfig{})
	defer session.Close(ctx)
	for _, cypher := range statements {
		res, err := session.Run(ctx, cypher, params)
		if err == nil {
			_, err = res.Consume(ctx)
		}
		if err != nil {
			return fmt.Errorf("neo4j: %w", err)
		}
	}
	return nil
}

// Write executes the statements in one transaction with the same parameters.
func (c *Client) Write(ctx context.Context, params map[string]any, statements ...string) error {
	session := c.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer session.Close(ctx)
	_, err := session.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		for _, cypher := range statements {
			res, err := tx.Run(ctx, cypher, params)
			if err != nil {
				return nil, err
			}
			if _, err := res.Consume(ctx); err != nil {
				return nil, err
			}
		}
		return nil, nil
	}, neo4j.WithTxTimeout(writeTimeout))
	if err != nil {
		return fmt.Errorf("neo4j: %w", err)
	}
	return nil
}
