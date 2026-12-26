# Millionaire City Rebuilt

Millionaire City Rebuilt is a fan-made local revival of the `0.501` Millionaire City Flash client. It is a TypeScript (Pixi.js) web client, a Go game server with local SQLite saves, and a desktop app (Wails) that bundles both. The original Flash game is not shipped; it is used only as a parity oracle (`tools/oracle`).

This project is not affiliated with Digital Chocolate, Ubisoft, or Facebook.

Current development status, verification results and known gaps: `docs/status.md`. Release notes: `docs/release-0.2.0.md`.

## Download And Play

Download the package for your system from GitHub Releases and install it: `-setup.exe` (Windows), `.dmg` (macOS), `.deb`, `.rpm` or `.tar.gz` (Linux;
unpack and run `millionaire-city`, needs WebKitGTK 4.1). Linux is the only system it has been tested on.

## Building

Needs only Go 1.26+. The first build downloads the few npm packages the client uses (versions and checksums from `package-lock.json`).
Node.js 22.12+ is only for the type checks and tests: `make install check conformance`.

```text
git clone https://github.com/wman810/millionaire-city-rebuilt.git
cd millionaire-city-rebuilt
make build run
```

`make help` lists the other targets.

## Browser Play

`make run` serves the client at `http://127.0.0.1:31803/` (saves in `~/mcity.sqlite`). Do not run it against the same save as the desktop app at the same time.

## Project Layout

- `apps/server-go`: local game server in Go (HTTP, HTTPS Facebook shim, SQLite persistence, launcher page, offline NPC friends); build with `make server`
- `tools/conformance`: black-box conformance suite for the server binary (`make conformance`)
- `apps/desktop`: Wails desktop app (system web view, game server in the same process)
- `packages/rules`: game rules used by the client
- `tools/build`: client bundler, development server and desktop packaging in Go
- `assets`: recovered game cache served by the local server
- `tools/oracle`: parity harness around the ORIGINAL Flash client (its own Electron 10 + Pepper Flash in `tools/oracle/flash`; never shipped)
- `generated`: generated private SWF copy, SQLite save data, downloaded tools, release runtime files, and local backups

## Game art

`apps/client/public-opt/` (optimised WebP/audio/fonts, about 275 MB) is committed so a fresh checkout renders completely: `make build run`
(`make build` uses it automatically). The full-size originals (`apps/client/public/`) are generated from the original SWF files by `tools/export_*.py`
and stay out of git. Art is derived from the original game's assets; see NOTICE.md.

## Desktop app

`make app-dev` builds and runs the desktop app; `make app` packs it for this OS into `apps/desktop/dist/`.
Details, save locations and CI: `apps/desktop/README.md`.
