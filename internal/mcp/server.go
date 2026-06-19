package mcp

import (
	"context"
	"encoding/json"
	"sync"
)

// Server is an MCP server that dispatches requests to registered handlers.
type Server struct {
	name    string
	version string

	mu        sync.RWMutex
	tools     []toolEntry
	resources []resourceEntry
	prompts   []promptEntry

	// notification fan-out: each active connection holds one channel
	notifyMu   sync.Mutex
	notifySubs map[int]chan []byte
	nextSubID  int
}

type toolEntry struct {
	def     Tool
	handler ToolHandler
}

type resourceEntry struct {
	def     Resource
	handler ResourceHandler
}

type promptEntry struct {
	def     Prompt
	handler PromptHandler
}

// ToolHandler handles a tools/call request.
type ToolHandler func(ctx context.Context, args map[string]json.RawMessage) (*ToolResult, error)

// ResourceHandler handles a resources/read request.
type ResourceHandler func(ctx context.Context, uri string) (*ResourceContent, error)

// PromptHandler handles a prompts/get request.
type PromptHandler func(ctx context.Context, args map[string]string) (*PromptResult, error)

// New creates a new MCP server with the given name and version.
func New(name, version string) *Server {
	return &Server{
		name:       name,
		version:    version,
		notifySubs: make(map[int]chan []byte),
	}
}

// subscribeNotify registers a new notification receiver for one connection.
// The caller must invoke the returned cancel func when the connection closes.
func (s *Server) subscribeNotify() (<-chan []byte, func()) {
	ch := make(chan []byte, 8)
	s.notifyMu.Lock()
	id := s.nextSubID
	s.nextSubID++
	s.notifySubs[id] = ch
	s.notifyMu.Unlock()
	return ch, func() {
		s.notifyMu.Lock()
		delete(s.notifySubs, id)
		close(ch)
		s.notifyMu.Unlock()
	}
}

// NotifyResourceUpdated broadcasts a notifications/resources/updated message to
// every currently connected MCP client, regardless of transport.
func (s *Server) NotifyResourceUpdated(uri string) {
	type params struct {
		URI string `json:"uri"`
	}
	msg, _ := json.Marshal(struct {
		JSONRPC string `json:"jsonrpc"`
		Method  string `json:"method"`
		Params  params `json:"params"`
	}{"2.0", "notifications/resources/updated", params{URI: uri}})

	s.notifyMu.Lock()
	defer s.notifyMu.Unlock()
	for _, ch := range s.notifySubs {
		select {
		case ch <- msg:
		default: // drop if subscriber is slow
		}
	}
}

// AddTool registers a tool with the server.
func (s *Server) AddTool(name, description string, inputSchema json.RawMessage, h ToolHandler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tools = append(s.tools, toolEntry{
		def:     Tool{Name: name, Description: description, InputSchema: inputSchema},
		handler: h,
	})
}

// AddResource registers a resource with the server.
func (s *Server) AddResource(uri, name, description, mimeType string, h ResourceHandler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resources = append(s.resources, resourceEntry{
		def:     Resource{URI: uri, Name: name, Description: description, MimeType: mimeType},
		handler: h,
	})
}

// AddPrompt registers a prompt with the server.
func (s *Server) AddPrompt(name, description string, arguments []PromptArgument, h PromptHandler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prompts = append(s.prompts, promptEntry{
		def:     Prompt{Name: name, Description: description, Arguments: arguments},
		handler: h,
	})
}

// Serve blocks until ctx is cancelled, dispatching messages from t.
func (s *Server) Serve(ctx context.Context, t Transport) error {
	return t.Serve(ctx, s.handle, s.subscribeNotify)
}
