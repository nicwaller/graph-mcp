package mcp

import (
	"context"
	"encoding/json"
	"fmt"

	"mindmap/internal/jsonrpc"
)

func (s *Server) handle(ctx context.Context, msg []byte) []byte {
	var req jsonrpc.Request
	if err := json.Unmarshal(msg, &req); err != nil {
		return jsonrpc.ErrResponse(json.RawMessage("null"), jsonrpc.ParseError, "parse error")
	}

	if req.IsNotification() {
		return nil
	}

	result, rpcErr := s.dispatch(ctx, req.Method, req.Params)
	if rpcErr != nil {
		return jsonrpc.ErrResponse(req.ID, rpcErr.Code, rpcErr.Message)
	}

	encoded, err := json.Marshal(result)
	if err != nil {
		return jsonrpc.ErrResponse(req.ID, jsonrpc.InternalError, "internal error")
	}
	return jsonrpc.OKResponse(req.ID, encoded)
}

func (s *Server) dispatch(ctx context.Context, method string, params json.RawMessage) (any, *jsonrpc.RPCError) {
	switch method {
	case "initialize":
		return s.doInitialize(ctx, params)
	case "ping":
		return struct{}{}, nil
	case "tools/list":
		return s.doToolsList()
	case "tools/call":
		return s.doToolsCall(ctx, params)
	case "resources/list":
		return s.doResourcesList()
	case "resources/read":
		return s.doResourcesRead(ctx, params)
	case "resources/subscribe", "resources/unsubscribe":
		return struct{}{}, nil
	case "prompts/list":
		return s.doPromptsList()
	case "prompts/get":
		return s.doPromptsGet(ctx, params)
	default:
		return nil, &jsonrpc.RPCError{Code: jsonrpc.MethodNotFound, Message: fmt.Sprintf("method not found: %s", method)}
	}
}

func (s *Server) doInitialize(_ context.Context, params json.RawMessage) (any, *jsonrpc.RPCError) {
	var p InitializeParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &jsonrpc.RPCError{Code: jsonrpc.InvalidParams, Message: "invalid params"}
	}
	return &InitializeResult{
		ProtocolVersion: protocolVersion,
		Capabilities: ServerCapabilities{
			Tools:     &struct{}{},
			Resources: &ResourceCapability{Subscribe: true},
			Prompts:   &struct{}{},
		},
		ServerInfo: ServerInfo{Name: s.name, Version: s.version},
	}, nil
}

func (s *Server) doToolsList() (any, *jsonrpc.RPCError) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	tools := make([]Tool, len(s.tools))
	for i, t := range s.tools {
		tools[i] = t.def
	}
	return &ToolsListResult{Tools: tools}, nil
}

func (s *Server) doToolsCall(ctx context.Context, params json.RawMessage) (any, *jsonrpc.RPCError) {
	var p ToolCallParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &jsonrpc.RPCError{Code: jsonrpc.InvalidParams, Message: "invalid params"}
	}

	s.mu.RLock()
	var entry *toolEntry
	for i := range s.tools {
		if s.tools[i].def.Name == p.Name {
			entry = &s.tools[i]
			break
		}
	}
	s.mu.RUnlock()

	if entry == nil {
		return nil, &jsonrpc.RPCError{Code: jsonrpc.InvalidParams, Message: fmt.Sprintf("tool not found: %s", p.Name)}
	}

	result, err := entry.handler(ctx, p.Arguments)
	if err != nil {
		return &ToolResult{Content: []Content{TextContent(err.Error())}, IsError: true}, nil
	}
	return result, nil
}

func (s *Server) doResourcesList() (any, *jsonrpc.RPCError) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	resources := make([]Resource, len(s.resources))
	for i, r := range s.resources {
		resources[i] = r.def
	}
	return &ResourcesListResult{Resources: resources}, nil
}

func (s *Server) doResourcesRead(ctx context.Context, params json.RawMessage) (any, *jsonrpc.RPCError) {
	var p ResourceReadParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &jsonrpc.RPCError{Code: jsonrpc.InvalidParams, Message: "invalid params"}
	}

	s.mu.RLock()
	var entry *resourceEntry
	for i := range s.resources {
		if s.resources[i].def.URI == p.URI {
			entry = &s.resources[i]
			break
		}
	}
	s.mu.RUnlock()

	if entry == nil {
		return nil, &jsonrpc.RPCError{Code: jsonrpc.InvalidParams, Message: fmt.Sprintf("resource not found: %s", p.URI)}
	}

	content, err := entry.handler(ctx, p.URI)
	if err != nil {
		return nil, &jsonrpc.RPCError{Code: jsonrpc.InternalError, Message: err.Error()}
	}
	return &ResourceReadResult{Contents: []ResourceContent{*content}}, nil
}

func (s *Server) doPromptsList() (any, *jsonrpc.RPCError) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	prompts := make([]Prompt, len(s.prompts))
	for i, p := range s.prompts {
		prompts[i] = p.def
	}
	return &PromptsListResult{Prompts: prompts}, nil
}

func (s *Server) doPromptsGet(ctx context.Context, params json.RawMessage) (any, *jsonrpc.RPCError) {
	var p PromptGetParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &jsonrpc.RPCError{Code: jsonrpc.InvalidParams, Message: "invalid params"}
	}

	s.mu.RLock()
	var entry *promptEntry
	for i := range s.prompts {
		if s.prompts[i].def.Name == p.Name {
			entry = &s.prompts[i]
			break
		}
	}
	s.mu.RUnlock()

	if entry == nil {
		return nil, &jsonrpc.RPCError{Code: jsonrpc.InvalidParams, Message: fmt.Sprintf("prompt not found: %s", p.Name)}
	}

	result, err := entry.handler(ctx, p.Arguments)
	if err != nil {
		return nil, &jsonrpc.RPCError{Code: jsonrpc.InternalError, Message: err.Error()}
	}
	return result, nil
}
