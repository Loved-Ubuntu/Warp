# SPDX-License-Identifier: GPL-3.0-or-later
BINARY  := warp
PREFIX  ?= $(HOME)/.local
VERSION ?= $(shell git describe --tags --always --dirty --exclude latest 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build install test clean

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) .

install: build
	install -Dm755 $(BINARY) $(PREFIX)/bin/$(BINARY)

test:
	go vet ./...
	go test ./...

clean:
	rm -f $(BINARY)
