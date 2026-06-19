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

func (t *TCPTransport) Serve(ctx context.Context, h MessageHandler, sub NotifySubscriber) error {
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
		go serveTCPConn(ctx, conn, h, sub)
	}
}

func serveTCPConn(ctx context.Context, conn net.Conn, h MessageHandler, sub NotifySubscriber) {
	defer conn.Close()

	notifyCh, unsub := sub()
	defer unsub()

	go func() {
		<-ctx.Done()
		conn.Close()
	}()

	lines := make(chan []byte)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(conn)
		scanner.Buffer(make([]byte, 1024*1024), 1024*1024)
		for scanner.Scan() {
			line := make([]byte, len(scanner.Bytes()))
			copy(line, scanner.Bytes())
			lines <- line
		}
	}()

	for {
		select {
		case line, ok := <-lines:
			if !ok {
				return
			}
			if len(line) == 0 {
				continue
			}
			if resp := h(ctx, line); resp != nil {
				fmt.Fprintf(conn, "%s\n", resp)
			}
		case msg, ok := <-notifyCh:
			if !ok {
				return
			}
			fmt.Fprintf(conn, "%s\n", msg)
		}
	}
}
