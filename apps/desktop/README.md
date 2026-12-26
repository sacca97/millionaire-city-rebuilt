# Desktop app

A [Wails](https://wails.io) window (the system's web view: WebKitGTK, WebView2 or WKWebView) around the web client. The game server
(`apps/server-go`, package `web`) runs in the same process on a free port of `127.0.0.1`; the window shows `ui/index.html` until it is up.

```
npm ci           # repository root, once
make app-dev     # build and run, without packing
make app         # packages for this OS and CPU in apps/desktop/dist/
```

`scripts/package.mjs` does the work: it builds the client (`public-opt` art when present, `OPT=0` for the originals; `--skip-client` reuses
the last build), copies the game files to `build/bin/workspace`, runs `wails build` and packs the result: `.tar.gz`, `.deb` and `.rpm` on
Linux, `.dmg` on macOS, an NSIS installer on Windows. Needs Node 22.12+, Go 1.26+, and

- Linux: `libwebkit2gtk-4.1-dev libgtk-3-dev` (Fedora: `webkit2gtk4.1-devel gtk3-devel`)
- macOS: the Xcode command line tools
- Windows: NSIS

Build on the system you target; `.github/workflows/build-portable.yml` (started by hand) builds all of them. The packages are not signed.

## Behaviour

- Saves: `<config dir>/millionaire-city-app/data/mcity.sqlite`, where the config dir is `~/.config`, `~/Library/Application Support` or
  `%APPDATA%`. This is the folder of the first (Electron) version, so don't change it. `desktop.log` and `data/backups/` are there too.
- `MCITY_USER_DATA_DIR` replaces that folder (use it for tests), `MCITY_DB_PATH` the save file, `MCITY_WORKSPACE_ROOT` the game files.
- A second start focuses the running window: two apps would share one save.
- If the server can't start, the window shows the error and it is written to `desktop.log`.
