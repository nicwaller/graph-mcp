package graph

import (
	"encoding/json"
	"sync"
)

type Node struct {
	ID   string            `json:"id"`
	Meta map[string]string `json:"meta,omitempty"`
}

type Edge struct {
	ID   string            `json:"id"`
	From string            `json:"from"`
	To   string            `json:"to"`
	Meta map[string]string `json:"meta,omitempty"`
}

type Snapshot struct {
	Nodes []Node `json:"nodes"`
	Edges []Edge `json:"edges"`
}

type Graph struct {
	mu          sync.RWMutex
	nodes       map[string]Node
	edges       map[string]Edge
	subsMu      sync.Mutex
	subscribers []chan []byte
}

func New() *Graph {
	return &Graph{
		nodes: make(map[string]Node),
		edges: make(map[string]Edge),
	}
}

func (g *Graph) SetNode(id string, meta map[string]string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.nodes[id] = Node{ID: id, Meta: meta}
	g.broadcast()
}

func (g *Graph) DeleteNode(id string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.nodes, id)
	g.broadcast()
}

func (g *Graph) SetEdge(id, from, to string, meta map[string]string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.edges[id] = Edge{ID: id, From: from, To: to, Meta: meta}
	g.broadcast()
}

func (g *Graph) DeleteEdge(id string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.edges, id)
	g.broadcast()
}

func (g *Graph) Clear() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.nodes = make(map[string]Node)
	g.edges = make(map[string]Edge)
	g.broadcast()
}

func (g *Graph) snapshot() Snapshot {
	nodes := make([]Node, 0, len(g.nodes))
	for _, n := range g.nodes {
		nodes = append(nodes, n)
	}
	edges := make([]Edge, 0, len(g.edges))
	for _, e := range g.edges {
		edges = append(edges, e)
	}
	return Snapshot{Nodes: nodes, Edges: edges}
}

func (g *Graph) Snapshot() Snapshot {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.snapshot()
}

// SubscribeWithSnapshot atomically captures the current graph state and registers
// a subscriber channel. The cancel func unregisters and closes the channel.
func (g *Graph) SubscribeWithSnapshot() (Snapshot, <-chan []byte, func()) {
	g.mu.Lock()
	snap := g.snapshot()
	ch := make(chan []byte, 8)
	g.subsMu.Lock()
	g.subscribers = append(g.subscribers, ch)
	g.subsMu.Unlock()
	g.mu.Unlock()

	cancel := func() {
		g.subsMu.Lock()
		defer g.subsMu.Unlock()
		for i, sub := range g.subscribers {
			if sub == ch {
				g.subscribers = append(g.subscribers[:i], g.subscribers[i+1:]...)
				close(ch)
				break
			}
		}
	}
	return snap, ch, cancel
}

// broadcast sends the current graph state to all subscribers.
// Must be called with g.mu write lock held.
func (g *Graph) broadcast() {
	data, err := json.Marshal(g.snapshot())
	if err != nil {
		return
	}
	g.subsMu.Lock()
	defer g.subsMu.Unlock()
	for _, ch := range g.subscribers {
		select {
		case ch <- data:
		default:
		}
	}
}
