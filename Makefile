# Millionaire City (TypeScript client + Go server). Requires Node 22.12+, npm and Go 1.26+. `make help` lists the targets.
SHELL := /bin/bash
PORT ?= 31803
DB ?= $(HOME)/mcity.sqlite
# OPT: auto = use apps/client/public-opt when it exists; 1 = force optimised assets; 0 = original assets
OPT ?= auto
SERVER_BIN := apps/server-go/bin/mcity-server$(shell go env GOEXE)

.PHONY: help install build server run dev conformance test typecheck check clean bundle bundle-small app app-dev missions-status

help:
	@echo "make install       npm ci for the game workspaces"
	@echo "make build         build the client (apps/client/dist); OPT=1|0|auto selects optimised assets"
	@echo "make server        build the game server (apps/server-go/bin)"
	@echo "make run           start the server on PORT=$(PORT) (builds the client and server first if needed); saves in DB=$(DB)"
	@echo "make dev           server + Vite dev client with hot reload (client on :5176)"
	@echo "make test          client and rules unit tests plus the Go server tests"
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
	npm run build -w @mcity/shared
	@if [ "$(OPT)" = "1" ] || { [ "$(OPT)" = "auto" ] && [ -d apps/client/public-opt ]; }; then \
	  echo "building client with optimised assets"; cd apps/client && MCITY_OPT=1 npx vite build; \
	else cd apps/client && npx vite build; fi

server:
	cd apps/server-go && go build -trimpath -o bin/ ./cmd/mcity-server

# run/dev/conformance always go through go build (cached when nothing changed), so edited server code is rebuilt.
run: server
	@[ -d apps/client/dist ] || $(MAKE) build
	MCITY_HTTP_PORT=$(PORT) MCITY_DB_PATH=$(DB) MCITY_DISABLE_FB_SHIM=1 $(SERVER_BIN)

dev: server
	@echo "server on :$(PORT), client dev server on :5176"
	@(MCITY_HTTP_PORT=$(PORT) MCITY_DB_PATH=$(DB) MCITY_DISABLE_FB_SHIM=1 $(SERVER_BIN)) & \
	 SERVER=$$!; trap 'kill $$SERVER 2>/dev/null' EXIT INT TERM; cd apps/client && MCITY_SERVER=http://127.0.0.1:$(PORT) npx vite

test: server
	npm run test -w @mcity/client
	npm run test -w @mcity/rules
	cd apps/server-go && go vet ./... && go test ./...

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
	node apps/desktop/scripts/package.mjs

app-dev:
	node apps/desktop/scripts/package.mjs --app-only
	apps/desktop/build/bin/millionaire-city

missions-status:
	python3 tools/missions/mark.py

clean:
	rm -rf apps/client/dist apps/server-go/bin apps/desktop/build/bin apps/desktop/dist
