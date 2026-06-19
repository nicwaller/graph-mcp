.PHONY: build

build:
	mkdir -p build
	go build -o build/mindmap ./cmd/mindmap
