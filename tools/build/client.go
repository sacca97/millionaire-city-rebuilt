package main

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"

	"github.com/andybalholm/brotli"
	"github.com/evanw/esbuild/pkg/api"
)

var (
	scriptTag   = regexp.MustCompile(`<script type="module" src="/(src/[^"]+)\.ts"></script>`)
	fontImport  = regexp.MustCompile(`^(@fontsource/[^/]+)/(\d+\.css)$`)
	textFile    = regexp.MustCompile(`\.(js|css|json|html|svg|txt|xml|mjs)$`)
	minCompress = 512
)

// publicDir is the art copied next to the bundle.
func publicDir(client string) string {
	optimised := filepath.Join(client, "public-opt")
	if os.Getenv("OPT") == "1" || os.Getenv("OPT") != "0" && exists(optimised) {
		return optimised
	}
	return filepath.Join(client, "public")
}

// bundleOptions are the settings shared by the build and the development server.
func bundleOptions(root string, entries []string) (api.BuildOptions, error) {
	packages, err := npmPackages(root)
	if err != nil {
		return api.BuildOptions{}, err
	}
	client := filepath.Join(root, "apps/client")
	return api.BuildOptions{
		AbsWorkingDir: client,
		EntryPoints:   entries,
		Outdir:        filepath.Join(client, "dist/assets"),
		PublicPath:    "/assets/",
		Bundle:        true,
		Format:        api.FormatESModule,
		Target:        api.ES2020, // plus the engines below: the oldest system web views the desktop app may get
		Engines:       []api.Engine{{Name: api.EngineChrome, Version: "87"}, {Name: api.EngineSafari, Version: "14"}},
		// Safari 14 only fails on rare destructuring forms, which esbuild cannot rewrite.
		Supported:  map[string]bool{"destructuring": true},
		Loader:     map[string]api.Loader{".woff": api.LoaderFile, ".woff2": api.LoaderFile},
		AssetNames: "[name]-[hash]",
		LogLevel:   api.LogLevelWarning,
		Plugins:    []api.Plugin{packagePlugin(packages)},
	}, nil
}

// packagePlugin finds npm packages in the pinned set, even if a node_modules from `npm ci` is around. Of the web fonts
// only the latin subset is shipped (the texts are English).
func packagePlugin(packages string) api.Plugin {
	return api.Plugin{Name: "npm", Setup: func(build api.PluginBuild) {
		build.OnResolve(api.OnResolveOptions{Filter: `^(pixi\.js|@fontsource/)`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
			if strings.HasPrefix(args.ResolveDir, packages) {
				return api.OnResolveResult{}, nil
			}
			result := build.Resolve(fontImport.ReplaceAllString(args.Path, "$1/latin-$2"),
				api.ResolveOptions{ResolveDir: packages, Kind: args.Kind, Importer: args.Importer})
			return api.OnResolveResult{Path: result.Path, SideEffects: sideEffects(result.SideEffects), Errors: result.Errors, Warnings: result.Warnings}, nil
		})
	}}
}

func sideEffects(has bool) api.SideEffects {
	if has {
		return api.SideEffectsTrue
	}
	return api.SideEffectsFalse
}

// buildClient replaces dist (default apps/client/dist) with a new build.
func buildClient(root, dist string) error {
	client := filepath.Join(root, "apps/client")
	if dist == "" {
		dist = filepath.Join(client, "dist")
	} else if entries, err := os.ReadDir(dist); err == nil && len(entries) > 0 && !exists(filepath.Join(dist, "index.html")) {
		return fmt.Errorf("%s is not empty and holds no earlier build", dist)
	}
	public := publicDir(client)
	if !exists(public) {
		return fmt.Errorf("%s is missing (see README.md, Game art)", public)
	}
	page, err := os.ReadFile(filepath.Join(client, "index.html"))
	if err != nil {
		return err
	}
	script := scriptTag.FindSubmatch(page)
	if script == nil {
		return errors.New("index.html has no module script")
	}
	options, err := bundleOptions(root, []string{string(script[1]) + ".ts"})
	if err != nil {
		return err
	}
	options.Outdir = filepath.Join(dist, "assets")
	options.EntryNames = "index-[hash]"
	options.MinifyWhitespace, options.MinifyIdentifiers, options.MinifySyntax = true, true, true
	options.LegalComments = api.LegalCommentsNone
	result := api.Build(options)
	if len(result.Errors) > 0 {
		return errors.New("bundling the client failed")
	}

	// Only touch the old build once the new one is known to be good.
	if err := os.RemoveAll(dist); err != nil {
		return err
	}
	if err := os.CopyFS(dist, os.DirFS(public)); err != nil {
		return err
	}
	var tags string
	for _, file := range result.OutputFiles {
		if err := write(file.Path, file.Contents); err != nil {
			return err
		}
		switch name := filepath.Base(file.Path); filepath.Ext(name) {
		case ".js":
			tags += fmt.Sprintf(`<script type="module" src="/assets/%s"></script>`, name)
		case ".css":
			tags += fmt.Sprintf(`<link rel="stylesheet" href="/assets/%s">`, name)
		}
	}
	page = bytes.Replace(page, script[0], []byte(tags), 1)
	if err := write(filepath.Join(dist, "index.html"), page); err != nil {
		return err
	}
	if err := compressAll(dist); err != nil {
		return err
	}
	fmt.Printf("client built in %s (art from %s)\n", dist, filepath.Base(public))
	return nil
}

func write(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// compressAll writes .br and .gz next to every text file (served by apps/server-go/web/files.go).
func compressAll(dir string) error {
	var paths []string
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && textFile.MatchString(path) {
			paths = append(paths, path)
		}
		return err
	})
	if err != nil {
		return err
	}
	errs := make([]error, len(paths))
	slots := make(chan struct{}, runtime.NumCPU())
	var wg sync.WaitGroup
	for i, path := range paths {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			errs[i] = compress(path)
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

func compress(path string) error {
	data, err := os.ReadFile(path)
	if err != nil || len(data) < minCompress {
		return err
	}
	var gz, br bytes.Buffer
	gzWriter, _ := gzip.NewWriterLevel(&gz, gzip.BestCompression)
	brWriter := brotli.NewWriterLevel(&br, brotli.BestCompression)
	_, gzErr := gzWriter.Write(data)
	_, brErr := brWriter.Write(data)
	if err := errors.Join(gzErr, brErr, gzWriter.Close(), brWriter.Close()); err != nil {
		return err
	}
	return errors.Join(os.WriteFile(path+".gz", gz.Bytes(), 0o644), os.WriteFile(path+".br", br.Bytes(), 0o644))
}
