package mcp

import (
	"bufio"
	"context"
	"fmt"
	"net"
)

// TCPTransport implements Transport over a TCP listener using newline-delimited JSON.
// Each accepted connection is served concurrently.
type TCPTransport struct {
	addr string
}

func NewTCPTransport(addr string) *TCPTransport {
	return &TCPTransport{addr: addr}
}

func (t *TCPTransport) Serve(ctx context.Context, h MessageHandler) error {
	ln, err := net.Listen("tcp", t.addr)
	if err != nil {
		return err
	}
	defer ln.Close()

	go func() {
		<-ctx.Done()
		ln.Close()
	}()

	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		go serveTCPConn(ctx, conn, h)
	}
}

func serveTCPConn(ctx context.Context, conn net.Conn, h MessageHandler) {
	defer conn.Close()

	go func() {
		<-ctx.Done()
		conn.Close()
	}()

	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 1024*1024), 1024*1024)

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		if resp := h(ctx, line); resp != nil {
			fmt.Fprintf(conn, "%s\n", resp)
		}
	}
}
