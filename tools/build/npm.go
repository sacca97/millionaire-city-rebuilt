package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type lockEntry struct {
	Version      string            `json:"version"`
	Resolved     string            `json:"resolved"`
	Integrity    string            `json:"integrity"`
	Dependencies map[string]string `json:"dependencies"`
}

// npmPackages makes the client's runtime dependencies available and returns the directory that holds node_modules.
// The directory name depends on the pinned versions, so changing the lock file fetches a new set.
func npmPackages(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, "package-lock.json"))
	if err != nil {
		return "", err
	}
	need, err := runtimePackages(data)
	if err != nil {
		return "", err
	}
	keys := make([]string, 0, len(need))
	for key := range need {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	sum := sha256.New()
	for _, key := range keys {
		fmt.Fprintln(sum, key, need[key].Integrity)
	}
	base := filepath.Join(root, "generated", "npm")
	dir := filepath.Join(base, hex.EncodeToString(sum.Sum(nil))[:16])
	if exists(dir) {
		return dir, nil
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(base, "tmp-") // renamed when complete, so an interrupted download is never used
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	fmt.Printf("fetching %d npm packages\n", len(keys))
	errs := make([]error, len(keys))
	var wg sync.WaitGroup
	for i, key := range keys {
		wg.Go(func() {
			if err := fetchPackage(need[key], filepath.Join(tmp, filepath.FromSlash(key))); err != nil {
				errs[i] = fmt.Errorf("%s: %w", key, err)
			}
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, dir); err != nil && !exists(dir) {
		return "", err
	}
	return dir, nil
}

// runtimePackages lists the lock entries reachable from the client's "dependencies" (not devDependencies).
func runtimePackages(lock []byte) (map[string]lockEntry, error) {
	var file struct {
		Packages map[string]lockEntry `json:"packages"`
	}
	if err := json.Unmarshal(lock, &file); err != nil {
		return nil, fmt.Errorf("package-lock.json: %w", err)
	}
	need := map[string]lockEntry{}
	var add func(from, name string) error
	add = func(from, name string) error {
		// Like Node: the nearest node_modules above the package that asks for it.
		for dir := from; ; dir = path.Dir(dir) {
			key := path.Join(dir, "node_modules", name)
			entry, ok := file.Packages[key]
			if !ok {
				if dir == "." {
					return fmt.Errorf("package-lock.json has no entry for %s", name)
				}
				continue
			}
			if !strings.HasPrefix(key, "node_modules/") {
				return fmt.Errorf("%s: only packages hoisted to the root node_modules are supported", key)
			}
			if _, done := need[key]; done {
				return nil
			}
			need[key] = entry
			for dep := range entry.Dependencies {
				if err := add(key, dep); err != nil {
					return err
				}
			}
			return nil
		}
	}
	for name := range file.Packages["apps/client"].Dependencies {
		if err := add("apps/client", name); err != nil {
			return nil, err
		}
	}
	return need, nil
}

func fetchPackage(entry lockEntry, dir string) error {
	client := http.Client{Timeout: 2 * time.Minute}
	response, err := client.Get(entry.Resolved)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", entry.Resolved, response.Status)
	}
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return err
	}
	return unpackPackage(data, entry.Integrity, dir)
}

// unpackPackage checks the tarball against the lock file and extracts it without its top directory.
func unpackPackage(data []byte, integrity, dir string) error {
	sum := sha512.Sum512(data)
	if "sha512-"+base64.StdEncoding.EncodeToString(sum[:]) != integrity {
		return errors.New("checksum differs from package-lock.json")
	}
	unzipped, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	for archive := tar.NewReader(unzipped); ; {
		header, err := archive.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		_, name, _ := strings.Cut(header.Name, "/")
		if header.Typeflag != tar.TypeReg {
			continue
		}
		if !filepath.IsLocal(filepath.FromSlash(name)) {
			return fmt.Errorf("unsafe path %q", header.Name)
		}
		target := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		file, err := os.Create(target)
		if err != nil {
			return err
		}
		_, err = io.Copy(file, archive)
		if err := errors.Join(err, file.Close()); err != nil {
			return err
		}
	}
}
