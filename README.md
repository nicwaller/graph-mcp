# graph-mcp

A graph visualization server with an MCP interface. Connect an AI assistant via MCP, then watch it build a live force-directed graph in your browser.

## Quick start

```sh
task serve
```

Builds the binary, starts the server, and opens http://localhost:8080.

## MCP connection

The server exposes MCP over two transports:

| Transport | Default address |
|-----------|----------------|
| SSE       | http://localhost:8080/sse |
| TCP       | localhost:9090 |

Add it to your MCP client (e.g. Claude Desktop `claude_desktop_config.json`):

```json
{
  "mcpServers": {
    "mindmap": {
      "url": "http://localhost:8080/sse"
    }
  }
}
```

Once connected, the assistant can call three tools:

- **`node`** — create, update, or delete nodes (supports batch)
- **`edge`** — create, update, or delete edges (supports batch)
- **`clear`** — reset the graph

Nodes accept `label`, `colour`, and `size` metadata. Edges accept a `cost` (lower = more closely related).

## Options

```
-mcp-addr  string   TCP address for MCP listener (default ":9090")
-web-dir   string   directory containing static web files (default "web")
-cache-file string  path to persist graph state (default: OS cache dir)
```

Graph state is persisted automatically and reloaded on restart.
