package main

import (
	"context"
	"flag"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"mindmap/internal/mcp"
)

func main() {
	smokeTest := flag.Bool("smoke-test", false, "run smoke test and exit after setup")
	mcpAddr := flag.String("mcp-addr", ":9090", "TCP address for MCP listener")
	flag.Parse()

	log.Logger = zerolog.New(os.Stderr).With().Timestamp().Logger()

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	mcpSrv := mcp.New("mindmap", "0.1.0")

	sseT := mcp.NewSSETransport()

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		log.Info().Str("method", r.Method).Str("path", r.URL.Path).Msg("request received")
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("Hello World"))
	})
	mux.Handle("/sse", sseT.HandleSSE())
	mux.Handle("/message", sseT.HandlePost())

	server := &http.Server{
		Addr:    ":8080",
		Handler: mux,
	}

	if *smokeTest {
		log.Info().Msg("smoke test mode: setup complete, exiting")
		return
	}

	go func() {
		if err := mcpSrv.Serve(ctx, sseT); err != nil && err != context.Canceled {
			log.Error().Err(err).Msg("SSE transport error")
		}
	}()

	go func() {
		log.Info().Str("addr", *mcpAddr).Msg("starting MCP TCP listener")
		if err := mcpSrv.Serve(ctx, mcp.NewTCPTransport(*mcpAddr)); err != nil && err != context.Canceled {
			log.Error().Err(err).Msg("MCP TCP transport error")
		}
	}()

	go func() {
		log.Info().Msg("starting server on :8080")
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error().Err(err).Msg("server error")
		}
	}()

	<-ctx.Done()
	log.Info().Msg("shutdown signal received")

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer shutdownCancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Error().Err(err).Msg("graceful shutdown failed")
	} else {
		log.Info().Msg("server shutdown complete")
	}
}
