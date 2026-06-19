# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Commands

```sh
make                          # build binary to build/mindmap
./build/mindmap               # run the server (listens on :8080)
./build/mindmap -smoke-test   # verify setup without starting the server
task smoke-test               # build then run smoke test
task clean                    # remove build/
```

Task runner (`task`) is available as an alternative to `make`. Both delegate to the same build steps.

## Architecture

Single-package Go HTTP server (`module mindmap`, Go 1.24.4). All code lives in `main.go`.

- Structured logging via `zerolog` to stderr
- HTTP mux on `:8080` (stdlib `net/http`)
- Graceful shutdown: listens for SIGINT/SIGTERM, 30-second drain timeout
- `-smoke-test` flag: exits after setup without binding the port — used by CI/health checks
