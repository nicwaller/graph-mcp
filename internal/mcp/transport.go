package mcp

import "context"

// MessageHandler processes a raw JSON-RPC message and returns a raw JSON response.
// Returns nil for notifications (no response should be sent).
type MessageHandler func(ctx context.Context, msg []byte) []byte

// Transport delivers JSON-RPC messages to a MessageHandler.
type Transport interface {
	Serve(ctx context.Context, h MessageHandler) error
}
