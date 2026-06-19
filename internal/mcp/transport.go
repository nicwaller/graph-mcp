package mcp

import "context"

// MessageHandler processes a raw JSON-RPC message and returns a raw JSON response.
// Returns nil for notifications (no response should be sent).
type MessageHandler func(ctx context.Context, msg []byte) []byte

// NotifySubscriber is called once per connection to obtain a channel of
// server-initiated notification messages and an unsubscribe func.
type NotifySubscriber func() (<-chan []byte, func())

// Transport delivers JSON-RPC messages to a MessageHandler.
// sub is called once per logical connection; the returned channel receives
// server-initiated notifications to be written to the peer.
type Transport interface {
	Serve(ctx context.Context, h MessageHandler, sub NotifySubscriber) error
}
