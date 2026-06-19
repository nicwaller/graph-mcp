package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"mindmap/internal/graph"
	"mindmap/internal/mcp"
)

const indexHTML = `<!DOCTYPE html>
<html>
<head><title>Mindmap</title></head>
<body>
<pre id="graph"></pre>
<script>
const es = new EventSource('/events');
es.onmessage = e => {
  document.getElementById('graph').textContent =
    JSON.stringify(JSON.parse(e.data), null, 2);
};
</script>
</body>
</html>`

func main() {
	smokeTest := flag.Bool("smoke-test", false, "run smoke test and exit after setup")
	mcpAddr := flag.String("mcp-addr", ":9090", "TCP address for MCP listener")
	flag.Parse()

	log.Logger = zerolog.New(os.Stderr).With().Timestamp().Logger()

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	mcpSrv := mcp.New("mindmap", "0.1.0")

	g := graph.New()
	graph.RegisterTools(g, mcpSrv)

	sseT := mcp.NewSSETransport()

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(indexHTML))
	})
	mux.HandleFunc("/events", func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming not supported", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")

		snap, ch, cancel := g.SubscribeWithSnapshot()
		defer cancel()

		if b, err := json.Marshal(snap); err == nil {
			fmt.Fprintf(w, "data: %s\n\n", b)
			flusher.Flush()
		}

		for {
			select {
			case <-r.Context().Done():
				return
			case msg, ok := <-ch:
				if !ok {
					return
				}
				fmt.Fprintf(w, "data: %s\n\n", msg)
				flusher.Flush()
			}
		}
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
