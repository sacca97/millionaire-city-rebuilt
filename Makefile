# Millionaire City (TypeScript client + Go server). Building and running needs Go 1.26+; Node 22.12+ is only for the TypeScript checks and tests. `make help` lists the targets.
SHELL := /bin/bash
PORT ?= 31803
DB ?= $(HOME)/mcity.sqlite
# OPT=1 forces the optimised art, OPT=0 the originals; unset uses apps/client/public-opt when it exists (tools/build).
BUILD := go -C tools/build run .
SERVER_BIN := apps/server-go/bin/mcity-server$(shell go env GOEXE)

.PHONY: help install build server run dev conformance test typecheck check clean bundle bundle-small app app-dev missions-status

help:
	@echo "make install       npm ci: Node packages for typecheck, test and conformance (not needed to build or run)"
	@echo "make build         build the client (apps/client/dist); OPT=0 uses the original art"
	@echo "make server        build the game server (apps/server-go/bin)"
	@echo "make run           start the server on PORT=$(PORT) (builds the client and server first if needed); saves in DB=$(DB)"
	@echo "make dev           server + development client that reloads on change (client on :5176)"
	@echo "make test          client and rules unit tests plus the Go tests"
	@echo "make conformance   black-box conformance suite against the server binary (tools/conformance)"
	@echo "make typecheck     tsc --noEmit for the client"
	@echo "make check         typecheck + test"
	@echo "make bundle        zip of the sources to build elsewhere (tools/make-bundle.sh); bundle-small uses optimised assets"
	@echo "make app           desktop packages for this OS (output in apps/desktop/dist/)"
	@echo "make app-dev       build and run the desktop app without packing it"
	@echo "make missions-status  regenerate docs/missions-status.md"
	@echo "make clean         remove build output"

install:
	npm ci

build:
	$(BUILD) client

server:
	cd apps/server-go && go build -trimpath -o bin/ ./cmd/mcity-server

# run/dev/conformance always go through go build (cached when nothing changed), so edited server code is rebuilt.
run: server
	@[ -d apps/client/dist ] || $(MAKE) build
	MCITY_HTTP_PORT=$(PORT) MCITY_DB_PATH=$(DB) MCITY_DISABLE_FB_SHIM=1 $(SERVER_BIN)

dev: server
	@(MCITY_HTTP_PORT=$(PORT) MCITY_DB_PATH=$(DB) MCITY_DISABLE_FB_SHIM=1 $(SERVER_BIN)) & \
	 SERVER=$$!; trap 'kill $$SERVER 2>/dev/null' EXIT INT TERM; MCITY_SERVER=http://127.0.0.1:$(PORT) $(BUILD) dev

test: server
	npm run test -w @mcity/client
	npm run test -w @mcity/rules
	cd apps/server-go && go vet ./... && go test ./...
	cd tools/build && go vet ./... && go test ./...

typecheck:
	cd apps/client && npx tsc --noEmit

conformance: server
	npm run conformance -w @mcity/conformance

check: typecheck test

bundle:
	tools/make-bundle.sh

bundle-small:
	tools/make-bundle.sh mcity-rewrite-bundle-small.zip --small

app:
	$(BUILD) desktop

app-dev:
	$(BUILD) desktop -app-only
	apps/desktop/build/bin/millionaire-city

missions-status:
	python3 tools/missions/mark.py

clean:
	rm -rf apps/client/dist apps/server-go/bin apps/desktop/build/bin apps/desktop/dist
