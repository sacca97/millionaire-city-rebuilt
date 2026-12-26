// Package web is the HTTP side of the server: static game assets, the built client, the /local API, POST /Game
// and the HTTPS Facebook stand-in.
package web

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type Config struct {
	WorkspaceRoot string
	DBPath        string
	// ClientDist is the built client, served at / when it holds an index.html. "" = apps/client/dist below WorkspaceRoot.
	ClientDist string

	HTTPPort, HTTPSPort, FacebookPort int // 0 picks a free port

	UserID         string
	Lang           string
	LaunchSecret   string
	UpgradesPerDay int // 0 = the game's default

	DisableFacebookShim bool
	RequireFacebookShim bool
	// Embedded in the desktop app: HTTP only, no TLS listeners.
	Embedded bool
}

func ConfigFromEnv() (Config, error) {
	env := func(name, def string) string {
		if v, ok := os.LookupEnv(name); ok {
			return v
		}
		return def
	}
	cfg := Config{
		WorkspaceRoot:       workspaceRoot(),
		DBPath:              os.Getenv("MCITY_DB_PATH"),
		ClientDist:          os.Getenv("MCITY_CLIENT_DIST"),
		UserID:              env("MCITY_UID", "100000000000001"),
		Lang:                env("MCITY_LANG", "en_US"),
		LaunchSecret:        os.Getenv("MCITY_LAUNCH_SECRET"),
		DisableFacebookShim: os.Getenv("MCITY_DISABLE_FB_SHIM") == "1",
		RequireFacebookShim: os.Getenv("MCITY_REQUIRE_FB_SHIM") == "1",
	}
	if cfg.DBPath == "" {
		cfg.DBPath = filepath.Join(cfg.WorkspaceRoot, "generated", "data", "mcity.sqlite")
	}
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("MCITY_UPGRADES_PER_DAY"))); err == nil && n >= 0 {
		cfg.UpgradesPerDay = n
	}
	for _, p := range []struct {
		name, def string
		port      *int
	}{
		{"MCITY_HTTP_PORT", "31803", &cfg.HTTPPort},
		{"MCITY_HTTPS_PORT", "31804", &cfg.HTTPSPort},
		{"MCITY_FACEBOOK_PORT", "443", &cfg.FacebookPort},
	} {
		raw := env(p.name, p.def)
		n, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 16)
		if err != nil {
			return cfg, fmt.Errorf("invalid value for %s: %q", p.name, raw)
		}
		*p.port = int(n)
	}
	return cfg, nil
}

func workspaceRoot() string {
	if v := os.Getenv("MCITY_WORKSPACE_ROOT"); v != "" {
		return v
	}
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}
	starts := []string{cwd}
	if exe, err := os.Executable(); err == nil {
		starts = append(starts, filepath.Dir(exe))
	}
	for _, dir := range starts {
		for {
			if info, err := os.Stat(filepath.Join(dir, "assets", "dchoc1-a.akamaihd.net")); err == nil && info.IsDir() {
				return dir
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return cwd
}

// mcityDir is the archived game, mounted at /mcity/0.501.
func (c Config) mcityDir() string {
	return filepath.Join(c.WorkspaceRoot, "assets", "dchoc1-a.akamaihd.net", "0.501", "mcity")
}

func (c Config) dataPath(elem ...string) string {
	return filepath.Join(append([]string{c.mcityDir(), "Datas"}, elem...)...)
}
