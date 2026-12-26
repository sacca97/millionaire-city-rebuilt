package main

import (
	"fmt"
	"mime"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/evanw/esbuild/pkg/api"
)

const (
	devAddress   = "127.0.0.1:5176"
	reloadScript = `<script>new EventSource("/__reload").onmessage = () => location.reload()</script>`
)

// devServer keeps the latest bundle in memory; apps/client/dist is not touched.
type devServer struct {
	client, public string
	mu             sync.Mutex
	files          map[string][]byte // by URL path
	changed        chan struct{}     // closed and replaced after each successful rebuild
}

// serveClient serves the client with source maps, rebuilds it on change and passes game requests to the game server
// (MCITY_SERVER, default http://127.0.0.1:31803).
func serveClient(root string) error {
	client := filepath.Join(root, "apps/client")
	server := &devServer{client: client, public: publicDir(client), changed: make(chan struct{})}
	pages, err := filepath.Glob(filepath.Join(client, "*.html"))
	if err != nil {
		return err
	}
	var entries []string
	for _, page := range pages {
		data, err := os.ReadFile(page)
		if err != nil {
			return err
		}
		if script := scriptTag.FindSubmatch(data); script != nil {
			entries = append(entries, string(script[1])+".ts")
		}
	}
	options, err := bundleOptions(root, entries)
	if err != nil {
		return err
	}
	options.Outbase, options.Sourcemap = ".", api.SourceMapLinked
	options.Target, options.Engines = api.ESNext, nil // the debug pages use top-level await
	options.Plugins = append(options.Plugins, api.Plugin{Name: "reload", Setup: func(build api.PluginBuild) {
		build.OnEnd(func(result *api.BuildResult) (api.OnEndResult, error) {
			if len(result.Errors) == 0 {
				server.update(options.Outdir, result.OutputFiles)
			}
			return api.OnEndResult{}, nil
		})
	}})
	context, contextErr := api.Context(options)
	if contextErr != nil {
		return contextErr
	}
	defer context.Dispose()
	context.Rebuild() // the first page load must find a bundle; errors are printed and fixed ones picked up by Watch
	if err := context.Watch(api.WatchOptions{}); err != nil {
		return err
	}

	target := os.Getenv("MCITY_SERVER")
	if target == "" {
		target = "http://127.0.0.1:31803"
	}
	game, err := url.Parse(target)
	if err != nil {
		return err
	}
	proxy := httputil.NewSingleHostReverseProxy(game)
	mux := http.NewServeMux()
	mux.Handle("/Game", proxy)
	mux.Handle("/mcity/", proxy)
	mux.HandleFunc("/__reload", server.reload)
	mux.HandleFunc("/", server.serve)
	fmt.Printf("client on http://%s/ (game server %s)\n", devAddress, target)
	return http.ListenAndServe(devAddress, mux)
}

func (s *devServer) update(outdir string, outputs []api.OutputFile) {
	files := map[string][]byte{}
	for _, file := range outputs {
		if name, err := filepath.Rel(outdir, file.Path); err == nil {
			files["/assets/"+filepath.ToSlash(name)] = file.Contents
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files = files
	close(s.changed)
	s.changed = make(chan struct{})
}

func (s *devServer) serve(w http.ResponseWriter, r *http.Request) {
	name := path.Clean("/" + r.URL.Path)
	if name == "/" {
		name = "/index.html"
	}
	w.Header().Set("Cache-Control", "no-cache")
	s.mu.Lock()
	data, bundled := s.files[name]
	s.mu.Unlock()
	if bundled {
		w.Header().Set("Content-Type", mime.TypeByExtension(path.Ext(name)))
		_, _ = w.Write(data)
		return
	}
	if path.Dir(name) == "/" && path.Ext(name) == ".html" {
		s.servePage(w, r, name)
		return
	}
	file := filepath.Join(s.public, filepath.FromSlash(name))
	if webp := strings.TrimSuffix(file, ".png") + ".webp"; strings.HasSuffix(file, ".png") && !exists(file) && exists(webp) {
		file = webp // the optimised art keeps its .png URLs
	}
	http.ServeFile(w, r, file)
}

func (s *devServer) servePage(w http.ResponseWriter, r *http.Request, name string) {
	page, err := os.ReadFile(filepath.Join(s.client, name))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	html := string(page)
	if script := scriptTag.FindStringSubmatch(html); script != nil {
		bundle := "/assets/" + script[1]
		tags := reloadScript + `<script type="module" src="` + bundle + `.js"></script>`
		s.mu.Lock()
		if s.files[bundle+".css"] != nil {
			tags += `<link rel="stylesheet" href="` + bundle + `.css">`
		}
		s.mu.Unlock()
		html = strings.Replace(html, script[0], tags, 1)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(html))
}

// reload tells the page (server-sent event) that a new bundle is ready.
func (s *devServer) reload(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	changed := s.changed
	s.mu.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	_ = http.NewResponseController(w).Flush()
	select {
	case <-changed:
		_, _ = fmt.Fprint(w, "data: reload\n\n")
	case <-r.Context().Done():
	}
}
