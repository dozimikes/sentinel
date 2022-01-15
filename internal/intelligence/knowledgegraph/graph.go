package knowledgegraph

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

type NodeType string

const (
	NodePerson   NodeType = "PERSON"
	NodeVehicle  NodeType = "VEHICLE"
	NodeDevice   NodeType = "DEVICE"
	NodeLocation NodeType = "LOCATION"
	NodeEvent    NodeType = "EVENT"
	NodeCase       NodeType = "CASE"
	NodeOrganization NodeType = "ORGANIZATION"
	NodeTrack    NodeType = "TRACK"
	NodeSensor   NodeType = "SENSOR"
)

type RelType string

const (
	RelSeenBy      RelType = "SEEN_BY"
	RelLocatedAt    RelType = "LOCATED_AT"
	RelAssociatedWith RelType = "ASSOCIATED_WITH"
	RelReportedIn    RelType = "REPORTED_IN"
	RelPartOf        RelType = "PART_OF"
	RelCorroborates  RelType = "CORROBORATES"
	RelDetected      RelType = "DETECTED"
	RelMembershipIn     RelType = "MEMBER_OF"
)

type Node struct {
	ID         string
	Type       NodeType
	Label      string
	Properties map[string]interface{}
	FirstSeen  time.Time
	LastSeen   time.Time
	Confidence float64
	DataSource string
}

type Edge struct {
	ID         string
	From       string
	To         string
	Type       RelType
	Properties map[string]interface{}
	Since      time.Time
	Confidence float64
	EvidenceID []string
}

type Graph interface {
	AddNode(ctx context.Context, n *Node) error
	AddEdge(ctx context.Context, e *Edge) error
	GetNode(ctx context.Context, id string) (*Node, error)
	QueryNeighbors(ctx context.Context, id string, hops int) ([]*Node, []*Edge, error)
	QueryPath(ctx context.Context, from, to string, maxDepth int) ([]*Node, []*Edge, error)
	QueryByType(ctx context.Context, t NodeType, since time.Time) ([]*Node, error)
}

type MemoryGraph struct {
	mu    sync.RWMutex
	nodes map[string]*Node
	edges map[string]*Edge
	outIdx map[string]map[string]*Edge
	inIdx  map[string]map[string]*Edge
}

func NewMemoryGraph() *MemoryGraph {
	return &MemoryGraph{
		nodes:  make(map[string]*Node),
		edges:  make(map[string]*Edge),
		outIdx: make(map[string]map[string]*Edge),
		inIdx:  make(map[string]map[string]*Edge),
	}
}

func (g *MemoryGraph) AddNode(ctx context.Context, n *Node) error {
	if n == nil || n.ID == "" {
		return errors.New("invalid node")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if existing, ok := g.nodes[n.ID]; ok {
		if n.LastSeen.After(existing.LastSeen) {
			existing.LastSeen = n.LastSeen
		}
		if existing.FirstSeen.IsZero() || n.FirstSeen.Before(existing.FirstSeen) {
			existing.FirstSeen = n.FirstSeen
		}
		for k, v := range n.Properties {
			existing.Properties[k] = v
		}
		return nil
	}
	cp := *n
	if cp.Properties == nil {
		cp.Properties = make(map[string]interface{})
	}
	g.nodes[n.ID] = &cp
	return nil
}

func (g *MemoryGraph) AddEdge(ctx context.Context, e *Edge) error {
	if e == nil || e.ID == "" {
		return errors.New("invalid edge")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	cp := *e
	g.edges[e.ID] = &cp
	if g.outIdx[e.From] == nil {
		g.outIdx[e.From] = make(map[string]*Edge)
	}
	g.outIdx[e.From][e.ID] = &cp
	if g.inIdx[e.To] == nil {
		g.inIdx[e.To] = make(map[string]*Edge)
	}
	g.inIdx[e.To][e.ID] = &cp
	return nil
}

func (g *MemoryGraph) GetNode(ctx context.Context, id string) (*Node, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	n, ok := g.nodes[id]
	if !ok {
		return nil, errors.New("not found")
	}
	cp := *n
	return &cp, nil
}

func (g *MemoryGraph) QueryNeighbors(ctx context.Context, id string, hops int) ([]*Node, []*Edge, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	visited := map[string]bool{id: true}
	nodesOut := []*Node{}
	edgesOut := []*Edge{}
	frontier := []string{id}
	for h := 0; h < max(hops, 1); h++ {
		next := []string{}
		for _, fid := range frontier {
			for _, e := range g.outIdx[fid] {
				if !visited[e.To] {
					visited[e.To] = true
					edgesOut = append(edgesOut, e)
					if n, ok := g.nodes[e.To]; ok {
						cp := *n
						nodesOut = append(nodesOut, &cp)
					}
					next = append(next, e.To)
				}
			}
		}
		frontier = next
	}
	return nodesOut, edgesOut, nil
}

// QueryPath finds the shortest path from `from` to `to` using breadth-first
// search up to maxDepth hops.  Returns the nodes and edges on the path, or
// an error if no path is found within the depth limit.
func (g *MemoryGraph) QueryPath(ctx context.Context, from, to string, maxDepth int) ([]*Node, []*Edge, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	if from == to {
		if n, ok := g.nodes[from]; ok {
			cp := *n
			return []*Node{&cp}, []*Edge{}, nil
		}
		return nil, nil, fmt.Errorf("node %s not found", from)
	}
	if maxDepth <= 0 {
		maxDepth = 10
	}

	type step struct {
		nodeID string
		depth  int
	}
	type crumb struct {
		prevID string
		edgeID string
	}

	visited := map[string]crumb{from: {"", ""}}
	queue := []step{{from, 0}}

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]

		if cur.depth >= maxDepth {
			continue
		}
		for _, e := range g.outIdx[cur.nodeID] {
			if _, seen := visited[e.To]; seen {
				continue
			}
			visited[e.To] = crumb{cur.nodeID, e.ID}
			if e.To == to {
				// Reconstruct path backward.
				nodesOut := []*Node{}
				edgesOut := []*Edge{}
				cursor := to
				for cursor != from {
					c := visited[cursor]
					if n, ok := g.nodes[cursor]; ok {
						cp := *n
						nodesOut = append([]*Node{&cp}, nodesOut...)
					}
					if c.edgeID != "" {
						if ed, ok := g.edges[c.edgeID]; ok {
							cp := *ed
							edgesOut = append([]*Edge{&cp}, edgesOut...)
						}
					}
					cursor = c.prevID
				}
				if n, ok := g.nodes[from]; ok {
					cp := *n
					nodesOut = append([]*Node{&cp}, nodesOut...)
				}
				return nodesOut, edgesOut, nil
			}
			queue = append(queue, step{e.To, cur.depth + 1})
		}
	}
	return nil, nil, fmt.Errorf("no path from %s to %s within %d hops", from, to, maxDepth)
}

func (g *MemoryGraph) QueryByType(ctx context.Context, t NodeType, since time.Time) ([]*Node, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	out := []*Node{}
	for _, n := range g.nodes {
		if n.Type == t && (since.IsZero() || n.LastSeen.After(since)) {
			cp := *n
			out = append(out, &cp)
		}
	}
	return out, nil
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
