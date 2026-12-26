// Command build bundles the web client and packs the desktop app. It needs only Go: esbuild does the bundling, and the
// few npm packages the client ships (PixiJS, fonts) are fetched at the versions pinned in package-lock.json.
//
//	go -C tools/build run . client [-out DIR]                       build apps/client/dist (or DIR)
//	go -C tools/build run . dev                                     client on :5176, reloads on change
//	go -C tools/build run . desktop [-app-only] [-skip-client]      build and pack apps/desktop
//
// OPT=1 uses the optimised art (apps/client/public-opt), OPT=0 the originals; by default public-opt when it exists.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "build:", err)
		os.Exit(1)
	}
}

func run() error {
	root, err := findRoot()
	if err != nil {
		return err
	}
	if len(os.Args) < 2 {
		return fmt.Errorf("usage: build client [-out DIR] | dev | desktop [-app-only] [-skip-client]")
	}
	flags := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	appOnly := flags.Bool("app-only", false, "desktop: build the app without packing it")
	skipClient := flags.Bool("skip-client", false, "desktop: use the client already in apps/client/dist")
	out := flags.String("out", "", "client: output directory instead of apps/client/dist")
	_ = flags.Parse(os.Args[2:])
	if *out != "" {
		if *out, err = filepath.Abs(*out); err != nil {
			return err
		}
	}
	switch os.Args[1] {
	case "client":
		return buildClient(root, *out)
	case "dev":
		return serveClient(root)
	case "desktop":
		return buildDesktop(root, *appOnly, *skipClient)
	}
	return fmt.Errorf("unknown command %q", os.Args[1])
}

// findRoot walks up to the repository root.
func findRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if exists(filepath.Join(dir, "package-lock.json")) && exists(filepath.Join(dir, "apps/client")) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("run this inside the repository")
		}
		dir = parent
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// command runs a program in dir with its output shown; env entries are KEY=value.
func command(dir string, env []string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = dir, append(os.Environ(), env...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}
