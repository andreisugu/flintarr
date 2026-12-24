BINARY := bin/flintarr
INSTALL_PATH := /usr/local/bin/flintarr

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

LDFLAGS := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.date=$(DATE)

.PHONY: all test build dev deploy clean vet

all: test build

vet:
	go vet ./...

test:
	CGO_ENABLED=0 go test -v ./...

build:
	mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o $(BINARY) ./cmd/flintarr

dev: build
	./$(BINARY) --listen 127.0.0.1:8990 --web-dir ./web

deploy: test build
	sudo install -m 0755 $(BINARY) $(INSTALL_PATH)
	sudo systemctl restart flintarr.service
	systemctl status flintarr.service --no-pager -n 10

clean:
	rm -rf bin
