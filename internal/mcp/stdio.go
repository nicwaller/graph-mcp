package mcp

import (
	"bufio"
	"context"
	"fmt"
	"os"
)

// StdioTransport implements Transport over stdin/stdout using newline-delimited JSON.
type StdioTransport struct{}

func NewStdioTransport() *StdioTransport {
	return &StdioTransport{}
}

func (t *StdioTransport) Serve(ctx context.Context, h MessageHandler, sub NotifySubscriber) error {
	notifyCh, unsub := sub()
	defer unsub()

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 1024*1024), 1024*1024)

	lines := make(chan []byte)
	go func() {
		defer close(lines)
		for scanner.Scan() {
			line := make([]byte, len(scanner.Bytes()))
			copy(line, scanner.Bytes())
			lines <- line
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case line, ok := <-lines:
			if !ok {
				return nil
			}
			if len(line) == 0 {
				continue
			}
			if resp := h(ctx, line); resp != nil {
				fmt.Fprintf(os.Stdout, "%s\n", resp)
			}
		case msg, ok := <-notifyCh:
			if !ok {
				return nil
			}
			fmt.Fprintf(os.Stdout, "%s\n", msg)
		}
	}
}
