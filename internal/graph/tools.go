package graph

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"mindmap/internal/mcp"
)

var nodeSchema = json.RawMessage(`{
  "type": "object",
  "required": ["items"],
  "properties": {
    "items": {
      "type": "array",
      "description": "One or more node operations to apply atomically.",
      "items": {
        "type": "object",
        "required": ["action", "id"],
        "properties": {
          "action": {"type": "string", "enum": ["set", "delete"], "description": "Upsert or remove the node"},
          "id":     {"type": "string", "description": "Unique node identifier"},
          "meta":   {
            "type": "object",
            "additionalProperties": {"type": "string"},
            "description": "Replaces all metadata on set. Well-known keys: \"label\" (display name), \"colour\" (CSS colour, e.g. \"#e05c5c\"), \"size\" (radius in px, e.g. \"48\")"
          }
        }
      }
    }
  }
}`)

var edgeSchema = json.RawMessage(`{
  "type": "object",
  "required": ["items"],
  "properties": {
    "items": {
      "type": "array",
      "description": "One or more edge operations to apply atomically.",
      "items": {
        "type": "object",
        "required": ["action", "id"],
        "properties": {
          "action": {"type": "string", "enum": ["set", "delete"], "description": "Upsert or remove the edge"},
          "id":     {"type": "string", "description": "Unique edge identifier"},
          "from":   {"type": "string", "description": "Source node ID; required when action is set"},
          "to":     {"type": "string", "description": "Target node ID; required when action is set"},
          "cost":   {"type": "number", "minimum": 0, "description": "Relationship cost. Lower = more closely related (0.1 strong, 1.0 normal, 10.0 distant). Always provide this."},
          "meta":   {"type": "object", "additionalProperties": {"type": "string"}, "description": "Additional metadata; replaces existing on set"}
        }
      }
    }
  }
}`)

func RegisterTools(g *Graph, srv *mcp.Server) {
	srv.AddResource("graph://state", "Graph", "Current graph snapshot as JSON", "application/json",
		func(ctx context.Context, uri string) (*mcp.ResourceContent, error) {
			data, err := json.Marshal(g.Snapshot())
			if err != nil {
				return nil, err
			}
			return &mcp.ResourceContent{URI: uri, MimeType: "application/json", Text: string(data)}, nil
		})

	srv.AddTool("clear", "Remove all nodes and edges, resetting the graph to empty", json.RawMessage(`{"type":"object","properties":{}}`),
		func(ctx context.Context, _ map[string]json.RawMessage) (*mcp.ToolResult, error) {
			g.Clear()
			return &mcp.ToolResult{Content: []mcp.Content{mcp.TextContent("graph cleared")}}, nil
		})

	srv.AddTool("node", "Create, update, or delete nodes. Pass items with a single element for one node.", nodeSchema,
		func(ctx context.Context, args map[string]json.RawMessage) (*mcp.ToolResult, error) {
			return handleNode(g, args)
		})

	srv.AddTool("edge", "Create, update, or delete edges. Always supply cost. Pass items with a single element for one edge.", edgeSchema,
		func(ctx context.Context, args map[string]json.RawMessage) (*mcp.ToolResult, error) {
			return handleEdge(g, args)
		})
}

func handleNode(g *Graph, args map[string]json.RawMessage) (*mcp.ToolResult, error) {
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(args["items"], &items); err != nil {
		return errResult("items must be an array"), nil
	}
	g.mu.Lock()
	for _, item := range items {
		if msg := applyNodeOp(g, item); msg != "" {
			g.mu.Unlock()
			return errResult(msg), nil
		}
	}
	g.broadcast()
	g.mu.Unlock()
	return &mcp.ToolResult{Content: []mcp.Content{mcp.TextContent(fmt.Sprintf("ok (%d)", len(items)))}}, nil
}

func applyNodeOp(g *Graph, args map[string]json.RawMessage) string {
	var action, id string
	if err := json.Unmarshal(args["action"], &action); err != nil {
		return "invalid action"
	}
	if err := json.Unmarshal(args["id"], &id); err != nil {
		return "invalid id"
	}
	switch action {
	case "set":
		var meta map[string]string
		if raw, ok := args["meta"]; ok {
			if err := json.Unmarshal(raw, &meta); err != nil {
				return "invalid meta"
			}
		}
		g.nodes[id] = Node{ID: id, Meta: meta}
	case "delete":
		delete(g.nodes, id)
	default:
		return fmt.Sprintf("unknown action %q", action)
	}
	return ""
}

func handleEdge(g *Graph, args map[string]json.RawMessage) (*mcp.ToolResult, error) {
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(args["items"], &items); err != nil {
		return errResult("items must be an array"), nil
	}
	g.mu.Lock()
	for _, item := range items {
		if msg := applyEdgeOp(g, item); msg != "" {
			g.mu.Unlock()
			return errResult(msg), nil
		}
	}
	g.broadcast()
	g.mu.Unlock()
	return &mcp.ToolResult{Content: []mcp.Content{mcp.TextContent(fmt.Sprintf("ok (%d)", len(items)))}}, nil
}

func applyEdgeOp(g *Graph, args map[string]json.RawMessage) string {
	var action, id string
	if err := json.Unmarshal(args["action"], &action); err != nil {
		return "invalid action"
	}
	if err := json.Unmarshal(args["id"], &id); err != nil {
		return "invalid id"
	}
	switch action {
	case "set":
		var from, to string
		if raw, ok := args["from"]; !ok || json.Unmarshal(raw, &from) != nil || from == "" {
			return "from is required for action set"
		}
		if raw, ok := args["to"]; !ok || json.Unmarshal(raw, &to) != nil || to == "" {
			return "to is required for action set"
		}
		var meta map[string]string
		if raw, ok := args["meta"]; ok {
			if err := json.Unmarshal(raw, &meta); err != nil {
				return "invalid meta"
			}
		}
		if raw, ok := args["cost"]; ok {
			var cost float64
			if err := json.Unmarshal(raw, &cost); err != nil {
				return "cost must be a number"
			}
			if meta == nil {
				meta = make(map[string]string)
			}
			meta["cost"] = strconv.FormatFloat(cost, 'f', -1, 64)
		}
		g.edges[id] = Edge{ID: id, From: from, To: to, Meta: meta}
	case "delete":
		delete(g.edges, id)
	default:
		return fmt.Sprintf("unknown action %q", action)
	}
	return ""
}

func errResult(msg string) *mcp.ToolResult {
	return &mcp.ToolResult{Content: []mcp.Content{mcp.TextContent(msg)}, IsError: true}
}
