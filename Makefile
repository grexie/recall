.PHONY: all build build-web build-go test clean dev

UNAME_S := $(shell uname -s)
ifeq ($(UNAME_S),Darwin)
	GO_LDFLAGS := -ldflags="-linkmode=external"
endif

all: build

build-web:
	cd web && npm install && npm run build

build-go:
	mkdir -p bin
	go build $(GO_LDFLAGS) -o bin/recalld ./cmd/recalld
ifeq ($(UNAME_S),Darwin)
	codesign --force --sign - bin/recalld
endif

build: build-web build-go

test:
	go test $(GO_LDFLAGS) -v ./...

clean:
	rm -rf bin web/dist/*

# Run 100% standalone & free local sentinel with Apple-like Local Web Memory Studio on http://127.0.0.1:7420
dev:
	go run $(GO_LDFLAGS) ./cmd/recalld serve --data-dir ./.recall-data/sentinel --mcp-addr 127.0.0.1:7420 --seed-demo
