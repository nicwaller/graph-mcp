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
  "required": ["action", "id"],
  "properties": {
    "action": {"type": "string", "enum": ["set", "delete"], "description": "Whether to upsert or remove the node"},
    "id":     {"type": "string", "description": "Unique node identifier"},
    "meta":   {
      "type": "object",
      "additionalProperties": {"type": "string"},
      "description": "String key/value metadata; replaces existing metadata on set. Well-known keys: \"label\" (display name), \"colour\" (CSS colour for the node circle, e.g. \"#e05c5c\" or \"royalblue\"), \"size\" (circle radius in pixels, e.g. \"24\" for small or \"60\" for large; default is 36)"
    }
  }
}`)

var edgeSchema = json.RawMessage(`{
  "type": "object",
  "required": ["action", "id"],
  "properties": {
    "action": {"type": "string", "enum": ["set", "delete"], "description": "Whether to upsert or remove the edge"},
    "id":     {"type": "string", "description": "Unique edge identifier"},
    "from":   {"type": "string", "description": "Source node ID; required when action is set"},
    "to":     {"type": "string", "description": "Target node ID; required when action is set"},
    "cost":   {"type": "number", "minimum": 0, "description": "Relationship cost or distance. Lower means more closely related (0.1 = very strong link, 1.0 = loose association, 10.0 = distant). Always provide this when creating an edge."},
    "meta":   {"type": "object", "additionalProperties": {"type": "string"}, "description": "Additional string key/value metadata; replaces existing metadata on set"}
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

	srv.AddTool("node", "Create, update, or delete a graph node", nodeSchema,
		func(ctx context.Context, args map[string]json.RawMessage) (*mcp.ToolResult, error) {
			return handleNode(g, args)
		})

	srv.AddTool("edge", "Create, update, or delete a graph edge. Always supply a cost value when creating an edge to express how closely related the nodes are.", edgeSchema,
		func(ctx context.Context, args map[string]json.RawMessage) (*mcp.ToolResult, error) {
			return handleEdge(g, args)
		})
}

func handleNode(g *Graph, args map[string]json.RawMessage) (*mcp.ToolResult, error) {
	var action, id string
	if err := json.Unmarshal(args["action"], &action); err != nil {
		return errResult("invalid action"), nil
	}
	if err := json.Unmarshal(args["id"], &id); err != nil {
		return errResult("invalid id"), nil
	}

	switch action {
	case "set":
		var meta map[string]string
		if raw, ok := args["meta"]; ok {
			if err := json.Unmarshal(raw, &meta); err != nil {
				return errResult("invalid meta"), nil
			}
		}
		g.SetNode(id, meta)
	case "delete":
		g.DeleteNode(id)
	default:
		return errResult(fmt.Sprintf("unknown action %q", action)), nil
	}

	return &mcp.ToolResult{Content: []mcp.Content{mcp.TextContent("ok")}}, nil
}

func handleEdge(g *Graph, args map[string]json.RawMessage) (*mcp.ToolResult, error) {
	var action, id string
	if err := json.Unmarshal(args["action"], &action); err != nil {
		return errResult("invalid action"), nil
	}
	if err := json.Unmarshal(args["id"], &id); err != nil {
		return errResult("invalid id"), nil
	}

	switch action {
	case "set":
		var from, to string
		if raw, ok := args["from"]; !ok || json.Unmarshal(raw, &from) != nil || from == "" {
			return errResult("from is required for action set"), nil
		}
		if raw, ok := args["to"]; !ok || json.Unmarshal(raw, &to) != nil || to == "" {
			return errResult("to is required for action set"), nil
		}
		var meta map[string]string
		if raw, ok := args["meta"]; ok {
			if err := json.Unmarshal(raw, &meta); err != nil {
				return errResult("invalid meta"), nil
			}
		}
		if raw, ok := args["cost"]; ok {
			var cost float64
			if err := json.Unmarshal(raw, &cost); err != nil {
				return errResult("cost must be a number"), nil
			}
			if meta == nil {
				meta = make(map[string]string)
			}
			meta["cost"] = strconv.FormatFloat(cost, 'f', -1, 64)
		}
		g.SetEdge(id, from, to, meta)
	case "delete":
		g.DeleteEdge(id)
	default:
		return errResult(fmt.Sprintf("unknown action %q", action)), nil
	}

	return &mcp.ToolResult{Content: []mcp.Content{mcp.TextContent("ok")}}, nil
}

func errResult(msg string) *mcp.ToolResult {
	return &mcp.ToolResult{Content: []mcp.Content{mcp.TextContent(msg)}, IsError: true}
}
