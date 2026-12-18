.PHONY: all build build-web build-go install test clean dev

UNAME_S := $(shell uname -s)
ifeq ($(UNAME_S),Darwin)
	GO_LDFLAGS := -ldflags="-linkmode=external"
endif

PREFIX ?= $(HOME)/.local/bin

all: build

build-web:
	cd web && npm install && npm run build

build-go:
	mkdir -p bin
	go build $(GO_LDFLAGS) -o bin/recalld ./cmd/recalld
	go build $(GO_LDFLAGS) -o bin/recall ./cmd/recall
ifeq ($(UNAME_S),Darwin)
	codesign --force --sign - -i com.grexie.recalld bin/recalld
	codesign --force --sign - -i com.grexie.recall bin/recall
endif

build: build-web build-go

install: build
	mkdir -p $(PREFIX)
	install -m 755 bin/recalld $(PREFIX)/recalld
	install -m 755 bin/recall $(PREFIX)/recall
ifeq ($(UNAME_S),Darwin)
	codesign --force --sign - -i com.grexie.recalld $(PREFIX)/recalld
	codesign --force --sign - -i com.grexie.recall $(PREFIX)/recall
endif

test:
	go test $(GO_LDFLAGS) -v ./...

clean:
	rm -rf bin web/dist/*

# Run 100% standalone & free local recalld with Apple-like Local Web Memory Studio on http://127.0.0.1:7420
dev:
	go run $(GO_LDFLAGS) ./cmd/recalld serve --data-dir ./.recall-data/node --mcp-addr 127.0.0.1:7420 --seed-demo
