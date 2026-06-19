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
	return &Server{name: name, version: version}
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
	return t.Serve(ctx, s.handle)
}
