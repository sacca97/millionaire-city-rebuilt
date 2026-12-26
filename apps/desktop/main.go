// Millionaire City desktop app: a Wails window (the system's web view) around the web client, with the game server running in
// this process. The server listens on a free port of 127.0.0.1 and the window loads the client from it.
package main

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sync"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"mcity/web"
)

// The splash page, shown until the server runs.
//
//go:embed ui
var ui embed.FS

// dataDir is where the save lives. The name comes from the first (Electron) version of the app: existing saves are there.
func dataDir() (string, error) {
	if dir := os.Getenv("MCITY_USER_DATA_DIR"); dir != "" {
		return dir, nil
	}
	config, err := os.UserConfigDir()
	return filepath.Join(config, "millionaire-city-app"), err
}

// bundledWorkspace is the folder with the game files that the installers put next to the program, "" when there is none.
func bundledWorkspace() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real // /usr/bin/millionaire-city is a link
	}
	for _, dir := range []string{"workspace", "../Resources/workspace"} { // the second one is a macOS app bundle
		dir = filepath.Join(filepath.Dir(exe), dir)
		if _, err := os.Stat(filepath.Join(dir, "assets")); err == nil {
			return dir
		}
	}
	return ""
}

func startServer(dir string) (*web.Server, error) {
	cfg, err := web.ConfigFromEnv()
	if err != nil {
		return nil, err
	}
	cfg.Embedded, cfg.HTTPPort, cfg.LaunchSecret = true, 0, ""
	if os.Getenv("MCITY_DB_PATH") == "" {
		cfg.DBPath = filepath.Join(dir, "data", "mcity.sqlite")
	}
	if bundled := bundledWorkspace(); bundled != "" && os.Getenv("MCITY_WORKSPACE_ROOT") == "" {
		cfg.WorkspaceRoot = bundled
	}
	if _, err := os.Stat(filepath.Join(cfg.WorkspaceRoot, "assets")); err != nil {
		return nil, fmt.Errorf("game files not found in %s", cfg.WorkspaceRoot)
	}
	server, err := web.Start(cfg)
	if err == nil {
		log.Printf("server on 127.0.0.1:%d, save %s", server.HTTPPort, cfg.DBPath)
	}
	return server, err
}

type app struct {
	dir    string
	ctx    context.Context
	start  sync.Once
	mu     sync.Mutex
	server *web.Server
}

// domReady runs when the splash page is up, and again after every later page load.
func (a *app) domReady(ctx context.Context) {
	a.start.Do(func() {
		go func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			server, err := startServer(a.dir)
			if err != nil {
				log.Printf("start failed: %v", err)
				text, _ := json.Marshal(err.Error())
				runtime.WindowExecJS(ctx, fmt.Sprintf("showError(%s)", text))
				return
			}
			a.server = server
			runtime.WindowExecJS(ctx, fmt.Sprintf("location.replace('http://127.0.0.1:%d/')", server.HTTPPort))
		}()
	})
}

func (a *app) shutdown(context.Context) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.server != nil {
		a.server.Stop()
	}
}

func (a *app) focus(options.SecondInstanceData) {
	if a.ctx != nil {
		runtime.WindowUnminimise(a.ctx)
		runtime.Show(a.ctx)
	}
}

func main() {
	dir, err := dataDir()
	if err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Fatal(err)
	}
	if file, err := os.OpenFile(filepath.Join(dir, "desktop.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
		log.SetOutput(io.MultiWriter(file, os.Stderr))
	}
	if os.Getenv("MCITY_SQLITE_SYNCHRONOUS") == "" {
		os.Setenv("MCITY_SQLITE_SYNCHRONOUS", "normal") // one local player: a power cut may cost the last seconds, never the save
	}

	a := &app{dir: dir}
	err = wails.Run(&options.App{
		Title: "Millionaire City", Width: 1280, Height: 800, MinWidth: 960, MinHeight: 600,
		BackgroundColour: options.NewRGB(0x87, 0xce, 0xeb),
		AssetServer:      &assetserver.Options{Assets: ui},
		OnStartup:        func(ctx context.Context) { a.ctx = ctx },
		OnDomReady:       a.domReady,
		OnShutdown:       a.shutdown,
		// Two apps would share one save.
		SingleInstanceLock: &options.SingleInstanceLock{UniqueId: "com.millionairecity.rebuilt.app", OnSecondInstanceLaunch: a.focus},
		// Without this Wails turns WebGL off on Linux.
		Linux: &linux.Options{ProgramName: "millionaire-city", WebviewGpuPolicy: linux.WebviewGpuPolicyOnDemand},
	})
	if err != nil {
		log.Fatal(err)
	}
}
