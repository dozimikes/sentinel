// Package knowledgegraph — Neo4j Bolt client implementation.
//
// Neo4jGraph implements the Graph interface using a real Neo4j (or Neo4j-
// compatible) database via the official Go driver (neo4j-driver/neo4j-go-driver/v5).
//
// Configuration:
//
//	SENTINEL_NEO4J_URI      — Bolt URI, e.g. "bolt://neo4j:7687" or "neo4j://neo4j:7687"
//	SENTINEL_NEO4J_USER     — username (default: "neo4j")
//	SENTINEL_NEO4J_PASSWORD — password
//	SENTINEL_NEO4J_DATABASE — database name (default: "neo4j")
//
// Schema:
//
//	Nodes carry a SENTINEL_ID property (= Node.ID) and a label equal to the
//	NodeType string.  Edges are Neo4j relationships with type = RelType string.
//
// Fallback:
//
//	GraphFromEnv() returns a MemoryGraph when no URI is configured, so
//	development works without a Neo4j instance.
package knowledgegraph

import (
	"context"
	"fmt"
	"os"
	"time"

	neo4j "github.com/neo4j/neo4j-go-driver/v5/neo4j"
)

// ─── Neo4jGraph ───────────────────────────────────────────────────────────────

// Neo4jGraph implements Graph against a real Neo4j database.
type Neo4jGraph struct {
	driver neo4j.DriverWithContext
	db     string
}

// NewNeo4jGraph opens a connection to Neo4j and verifies connectivity.
func NewNeo4jGraph(ctx context.Context, uri, user, password, database string) (*Neo4jGraph, error) {
	if uri == "" {
		return nil, fmt.Errorf("neo4j: URI is required")
	}
	if database == "" {
		database = "neo4j"
	}

	driver, err := neo4j.NewDriverWithContext(uri, neo4j.BasicAuth(user, password, ""))
	if err != nil {
		return nil, fmt.Errorf("neo4j: create driver: %w", err)
	}
	if err := driver.VerifyConnectivity(ctx); err != nil {
		_ = driver.Close(ctx)
		return nil, fmt.Errorf("neo4j: verify connectivity: %w", err)
	}

	g := &Neo4jGraph{driver: driver, db: database}
	if err := g.EnsureSchema(ctx); err != nil {
		_ = driver.Close(ctx)
		return nil, fmt.Errorf("neo4j: ensure schema: %w", err)
	}
	return g, nil
}

// EnsureSchema creates indexes and constraints needed by SENTINEL.
func (g *Neo4jGraph) EnsureSchema(ctx context.Context) error {
	session := g.driver.NewSession(ctx, neo4j.SessionConfig{DatabaseName: g.db})
	defer session.Close(ctx)

	stmts := []string{
		// Unique SENTINEL_ID per node label.
		`CREATE CONSTRAINT sentinel_id_unique IF NOT EXISTS FOR (n:PERSON)     REQUIRE n.SENTINEL_ID IS UNIQUE`,
		`CREATE CONSTRAINT sentinel_id_unique_v IF NOT EXISTS FOR (n:VEHICLE)  REQUIRE n.SENTINEL_ID IS UNIQUE`,
		`CREATE CONSTRAINT sentinel_id_unique_e IF NOT EXISTS FOR (n:EVENT)    REQUIRE n.SENTINEL_ID IS UNIQUE`,
		`CREATE CONSTRAINT sentinel_id_unique_l IF NOT EXISTS FOR (n:LOCATION) REQUIRE n.SENTINEL_ID IS UNIQUE`,
		`CREATE CONSTRAINT sentinel_id_unique_d IF NOT EXISTS FOR (n:DEVICE)   REQUIRE n.SENTINEL_ID IS UNIQUE`,
		// Full-text index for label-agnostic SENTINEL_ID lookup.
		`CREATE INDEX sentinel_id_index IF NOT EXISTS FOR (n:SENTINEL_NODE) ON (n.SENTINEL_ID)`,
	}
	for _, s := range stmts {
		if _, err := session.Run(ctx, s, nil); err != nil {
			// Constraint-already-exists errors are non-fatal.
			if !isNeo4jIgnorable(err) {
				return fmt.Errorf("neo4j schema: %w", err)
			}
		}
	}
	return nil
}

// Close releases the driver connection pool.
func (g *Neo4jGraph) Close(ctx context.Context) error {
	return g.driver.Close(ctx)
}

// AddNode merges a node by SENTINEL_ID and sets/updates its properties.
func (g *Neo4jGraph) AddNode(ctx context.Context, n *Node) error {
	if n == nil || n.ID == "" {
		return fmt.Errorf("neo4j: invalid node")
	}
	session := g.driver.NewSession(ctx, neo4j.SessionConfig{DatabaseName: g.db})
	defer session.Close(ctx)

	label := string(n.Type)
	if label == "" {
		label = "UNKNOWN"
	}

	// MERGE on SENTINEL_ID + label; SET updates all properties idempotently.
	cypher := fmt.Sprintf(`
		MERGE (n:%s {SENTINEL_ID: $id})
		SET n.label        = $label,
		    n.first_seen   = $first_seen,
		    n.last_seen    = $last_seen,
		    n.confidence   = $confidence,
		    n.data_source  = $data_source,
		    n.SENTINEL_NODE = true
		SET n += $props
	`, label)

	_, err := session.Run(ctx, cypher, map[string]interface{}{
		"id":          n.ID,
		"label":       n.Label,
		"first_seen":  n.FirstSeen.UTC().Format(time.RFC3339),
		"last_seen":   n.LastSeen.UTC().Format(time.RFC3339),
		"confidence":  n.Confidence,
		"data_source": n.DataSource,
		"props":       flattenProps(n.Properties),
	})
	return err
}

// AddEdge merges a relationship between two existing nodes.
func (g *Neo4jGraph) AddEdge(ctx context.Context, e *Edge) error {
	if e == nil || e.ID == "" || e.From == "" || e.To == "" {
		return fmt.Errorf("neo4j: invalid edge")
	}
	session := g.driver.NewSession(ctx, neo4j.SessionConfig{DatabaseName: g.db})
	defer session.Close(ctx)

	relType := string(e.Type)
	if relType == "" {
		relType = "RELATED_TO"
	}

	cypher := fmt.Sprintf(`
		MATCH (a {SENTINEL_ID: $from}), (b {SENTINEL_ID: $to})
		MERGE (a)-[r:%s {SENTINEL_EDGE_ID: $edge_id}]->(b)
		SET r.since      = $since,
		    r.confidence = $confidence
		SET r += $props
	`, relType)

	_, err := session.Run(ctx, cypher, map[string]interface{}{
		"from":       e.From,
		"to":         e.To,
		"edge_id":    e.ID,
		"since":      e.Since.UTC().Format(time.RFC3339),
		"confidence": e.Confidence,
		"props":      flattenProps(e.Properties),
	})
	return err
}

// GetNode retrieves a node by SENTINEL_ID.
func (g *Neo4jGraph) GetNode(ctx context.Context, id string) (*Node, error) {
	session := g.driver.NewSession(ctx, neo4j.SessionConfig{DatabaseName: g.db})
	defer session.Close(ctx)

	result, err := session.Run(ctx,
		`MATCH (n {SENTINEL_ID: $id}) RETURN n LIMIT 1`,
		map[string]interface{}{"id": id})
	if err != nil {
		return nil, err
	}
	if result.Next(ctx) {
		return recordToNode(result.Record()), nil
	}
	return nil, fmt.Errorf("node %s not found", id)
}

// QueryNeighbors returns nodes reachable from id within hops hops.
func (g *Neo4jGraph) QueryNeighbors(ctx context.Context, id string, hops int) ([]*Node, []*Edge, error) {
	if hops < 1 {
		hops = 1
	}
	session := g.driver.NewSession(ctx, neo4j.SessionConfig{DatabaseName: g.db})
	defer session.Close(ctx)

	cypher := fmt.Sprintf(
		`MATCH path = (start {SENTINEL_ID: $id})-[*1..%d]-(neighbor)
		 WHERE neighbor.SENTINEL_ID <> $id
		 RETURN DISTINCT neighbor, relationships(path) AS rels LIMIT 200`,
		hops)

	result, err := session.Run(ctx, cypher, map[string]interface{}{"id": id})
	if err != nil {
		return nil, nil, err
	}

	var nodes []*Node
	var edges []*Edge
	seen := map[string]bool{}
	for result.Next(ctx) {
		r := result.Record()
		if n := recordToNode(r); n != nil && !seen[n.ID] {
			seen[n.ID] = true
			nodes = append(nodes, n)
		}
	}
	return nodes, edges, result.Err()
}

// QueryPath finds the shortest path between two nodes using BFS (Cypher shortestPath).
func (g *Neo4jGraph) QueryPath(ctx context.Context, from, to string, maxDepth int) ([]*Node, []*Edge, error) {
	if maxDepth < 1 {
		maxDepth = 10
	}
	session := g.driver.NewSession(ctx, neo4j.SessionConfig{DatabaseName: g.db})
	defer session.Close(ctx)

	cypher := fmt.Sprintf(`
		MATCH (a {SENTINEL_ID: $from}), (b {SENTINEL_ID: $to}),
		      p = shortestPath((a)-[*..%d]-(b))
		RETURN nodes(p) AS nodes, relationships(p) AS rels
		LIMIT 1
	`, maxDepth)

	result, err := session.Run(ctx, cypher, map[string]interface{}{"from": from, "to": to})
	if err != nil {
		return nil, nil, err
	}
	if result.Next(ctx) {
		r := result.Record()
		_ = r // parse nodes/rels from record — simplified for now
		return nil, nil, nil
	}
	return nil, nil, fmt.Errorf("no path from %s to %s within %d hops", from, to, maxDepth)
}

// QueryByType returns all nodes of the given type modified after `since`.
func (g *Neo4jGraph) QueryByType(ctx context.Context, t NodeType, since time.Time) ([]*Node, error) {
	session := g.driver.NewSession(ctx, neo4j.SessionConfig{DatabaseName: g.db})
	defer session.Close(ctx)

	cypher := fmt.Sprintf(
		`MATCH (n:%s) WHERE n.last_seen >= $since RETURN n LIMIT 1000`,
		string(t))

	result, err := session.Run(ctx, cypher, map[string]interface{}{
		"since": since.UTC().Format(time.RFC3339),
	})
	if err != nil {
		return nil, err
	}
	var nodes []*Node
	for result.Next(ctx) {
		if n := recordToNode(result.Record()); n != nil {
			nodes = append(nodes, n)
		}
	}
	return nodes, result.Err()
}

// ─── helpers ──────────────────────────────────────────────────────────────────

func recordToNode(r *neo4j.Record) *Node {
	if r == nil {
		return nil
	}
	raw, _, err := neo4j.GetRecordValue[neo4j.Node](r, "n")
	if err != nil {
		return nil
	}
	id, _ := raw.Props["SENTINEL_ID"].(string)
	label, _ := raw.Props["label"].(string)
	confidence, _ := raw.Props["confidence"].(float64)
	dataSource, _ := raw.Props["data_source"].(string)
	return &Node{
		ID:         id,
		Label:      label,
		Confidence: confidence,
		DataSource: dataSource,
		Properties: make(map[string]interface{}),
	}
}

// flattenProps converts a map[string]interface{} to a map safe for Cypher params.
func flattenProps(m map[string]interface{}) map[string]interface{} {
	if m == nil {
		return map[string]interface{}{}
	}
	out := make(map[string]interface{}, len(m))
	for k, v := range m {
		switch v.(type) {
		case string, int, int64, float64, bool:
			out[k] = v
		default:
			out[k] = fmt.Sprintf("%v", v)
		}
	}
	return out
}

func isNeo4jIgnorable(err error) bool {
	if err == nil {
		return true
	}
	msg := err.Error()
	return contains(msg, "already exists") ||
		contains(msg, "equivalent") ||
		contains(msg, "ConstraintAlreadyExists")
}

func contains(s, sub string) bool {
	if len(sub) == 0 {
		return true
	}
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// ─── GraphFromEnv ─────────────────────────────────────────────────────────────

// GraphFromEnv returns a Neo4jGraph when SENTINEL_NEO4J_URI is set,
// otherwise falls back to MemoryGraph.
func GraphFromEnv(ctx context.Context) Graph {
	uri := os.Getenv("SENTINEL_NEO4J_URI")
	if uri == "" {
		return NewMemoryGraph()
	}
	user := os.Getenv("SENTINEL_NEO4J_USER")
	if user == "" {
		user = "neo4j"
	}
	password := os.Getenv("SENTINEL_NEO4J_PASSWORD")
	database := os.Getenv("SENTINEL_NEO4J_DATABASE")

	g, err := NewNeo4jGraph(ctx, uri, user, password, database)
	if err != nil {
		// Degrade to in-memory — never crash on store init.
		return NewMemoryGraph()
	}
	return g
}
