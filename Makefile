SWAG   := $(shell go env GOPATH)/bin/swag
BINARY := goUp
VERSION := $(shell git describe --tags --always --dirty)
ARGS ?= ""

# Detect package manager: prefer the one matching the existing lock file,
# then fall back to whatever is installed, then plain npm.
PM := $(shell \
  if [ -f frontend/pnpm-lock.yaml ] && command -v pnpm >/dev/null 2>&1; then echo pnpm; \
  elif [ -f frontend/bun.lockb ]     && command -v bun  >/dev/null 2>&1; then echo bun;  \
  elif [ -f frontend/yarn.lock ]     && command -v yarn >/dev/null 2>&1; then echo yarn; \
  elif command -v pnpm >/dev/null 2>&1; then echo pnpm; \
  elif command -v yarn >/dev/null 2>&1; then echo yarn; \
  elif command -v bun  >/dev/null 2>&1; then echo bun;  \
  else echo npm; fi)

.PHONY: all docs build fmt lint test clean prof dev frontend docker

all: docs lint fmt test build

dev:
	cd frontend && $(PM) run build
	cd db && sqlc generate
	go run . $(ARGS)

IMAGE  ?= goup:local
DOCKER ?= docker
# Lockfile-strict install per package manager (npm uses `ci`)
PM_INSTALL := $(if $(filter npm,$(PM)),npm ci,$(PM) install --frozen-lockfile)

# Build static frontend assets into server/static (embedded by Go, copied by Docker)
frontend:
	cd frontend && $(PM_INSTALL) && $(PM) run build

# Docker image expects server/static to be prebuilt
docker: frontend
	$(DOCKER) build --build-arg VERSION=$(VERSION) -t $(IMAGE) .

docs:
	$(SWAG) init -g main.go -o docs

build:
	cd frontend && $(PM) run build
	cd db && sqlc generate
	go build -ldflags "-s -w -X goUp/utils.Version=$(VERSION)" -o $(BINARY) .

fmt:
	golangci-lint fmt ./...

lint:
	cd frontend && $(PM) lint && cd ../
	# build before lint
	# so static files can be embedded
	# on fresh projects
	cd frontend && $(PM) build && cd ../
	golangci-lint run ./...

test:
	go test ./... -cover -race

prof:
	mkdir -p perf
	go test -benchmem -cpuprofile=perf/server.cpu.out -memprofile=perf/server.mem.out ./server
	go test -benchmem -cpuprofile=perf/config.cpu.out -memprofile=perf/config.mem.out ./config
	go test -benchmem -cpuprofile=perf/store.cpu.out -memprofile=perf/store.mem.out ./store
	go test -benchmem -cpuprofile=perf/monitor.cpu.out -memprofile=perf/monitor.mem.out ./monitor
	go test -benchmem -cpuprofile=perf/triggers.cpu.out -memprofile=perf/triggers.mem.out ./triggers
	go test -benchmem -cpuprofile=perf/utils.cpu.out -memprofile=perf/utils.mem.out ./utils
	go test -benchmem -cpuprofile=perf/workers.cpu.out -memprofile=perf/workers.mem.out ./workers

clean:
	rm -f $(BINARY)
	rm -rf perf
	rm -f *.test
