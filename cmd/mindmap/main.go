package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"mindmap/internal/graph"
	"mindmap/internal/mcp"
)

func main() {
	smokeTest := flag.Bool("smoke-test", false, "run smoke test and exit after setup")
	mcpAddr := flag.String("mcp-addr", ":9090", "TCP address for MCP listener")
	webDir := flag.String("web-dir", "web", "directory containing static web files")
	cacheFile := flag.String("cache-file", defaultCacheFile(), "path to persist graph state")
	flag.Parse()

	log.Logger = zerolog.New(os.Stderr).With().Timestamp().Logger()

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	mcpSrv := mcp.New("mindmap", "0.1.0")

	g := graph.New()
	if err := g.Load(*cacheFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Warn().Err(err).Str("path", *cacheFile).Msg("could not load cached graph")
	} else if err == nil {
		log.Info().Str("path", *cacheFile).Msg("loaded cached graph")
	}
	graph.RegisterTools(g, mcpSrv)

	sseT := mcp.NewSSETransport()

	mux := http.NewServeMux()

	// REST API — node mutations
	mux.HandleFunc("POST /api/nodes", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID   string            `json:"id"`
			Meta map[string]string `json:"meta"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ID == "" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		g.SetNode(body.ID, body.Meta)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /api/nodes/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if id == "" {
			http.Error(w, "missing id", http.StatusBadRequest)
			return
		}
		g.DeleteNode(id)
		w.WriteHeader(http.StatusNoContent)
	})

	// REST API — edge mutations
	mux.HandleFunc("POST /api/edges", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID   string            `json:"id"`
			From string            `json:"from"`
			To   string            `json:"to"`
			Meta map[string]string `json:"meta"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ID == "" || body.From == "" || body.To == "" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		g.SetEdge(body.ID, body.From, body.To, body.Meta)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /api/edges/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if id == "" {
			http.Error(w, "missing id", http.StatusBadRequest)
			return
		}
		g.DeleteEdge(id)
		w.WriteHeader(http.StatusNoContent)
	})

	// SSE live updates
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

	// Static web files — must be last (catch-all)
	mux.Handle("/", http.FileServer(http.Dir(*webDir)))

	server := &http.Server{
		Addr:    ":8080",
		Handler: mux,
	}

	if *smokeTest {
		log.Info().Msg("smoke test mode: setup complete, exiting")
		return
	}

	// Forward graph mutations to connected MCP clients as resource-update notifications.
	_, graphChanges, cancelGraphSub := g.SubscribeWithSnapshot()
	go func() {
		defer cancelGraphSub()
		for {
			select {
			case <-ctx.Done():
				return
			case _, ok := <-graphChanges:
				if !ok {
					return
				}
				mcpSrv.NotifyResourceUpdated("graph://state")
			}
		}
	}()

	// Persist graph changes to disk, debounced to avoid hammering on burst updates.
	_, persistCh, cancelPersist := g.SubscribeWithSnapshot()
	go func() {
		defer cancelPersist()
		var pending <-chan time.Time
		dirty := false
		for {
			select {
			case <-ctx.Done():
				if dirty {
					if err := g.Save(*cacheFile); err != nil {
						log.Error().Err(err).Msg("final graph save failed")
					}
				}
				return
			case _, ok := <-persistCh:
				if !ok {
					return
				}
				dirty = true
				pending = time.After(300 * time.Millisecond)
			case <-pending:
				pending = nil
				if err := g.Save(*cacheFile); err != nil {
					log.Error().Err(err).Msg("graph save failed")
				}
				dirty = false
			}
		}
	}()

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

func defaultCacheFile() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "mindmap", "graph.json")
}
