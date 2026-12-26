package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha512"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

func tarball(t *testing.T, name string) ([]byte, string) {
	t.Helper()
	var out bytes.Buffer
	gz := gzip.NewWriter(&out)
	archive := tar.NewWriter(gz)
	if err := archive.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: 2, Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	_, _ = archive.Write([]byte("ok"))
	_ = archive.Close()
	_ = gz.Close()
	sum := sha512.Sum512(out.Bytes())
	return out.Bytes(), "sha512-" + base64.StdEncoding.EncodeToString(sum[:])
}

func TestUnpackPackage(t *testing.T) {
	dir := t.TempDir()
	data, integrity := tarball(t, "package/lib/index.js")
	if err := unpackPackage(data, integrity, dir); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "lib/index.js")); string(got) != "ok" {
		t.Fatalf("got %q", got)
	}
	if unpackPackage(append(data, 0), integrity, t.TempDir()) == nil {
		t.Fatal("changed tarball accepted")
	}
	data, integrity = tarball(t, "package/../../evil.js")
	if unpackPackage(data, integrity, t.TempDir()) == nil {
		t.Fatal("path outside the package accepted")
	}
}

func TestRuntimePackages(t *testing.T) {
	need, err := runtimePackages([]byte(`{"packages":{
		"apps/client":{"dependencies":{"a":"1"},"devDependencies":{"dev":"1"}},
		"node_modules/a":{"dependencies":{"@s/b":"1"}},
		"node_modules/@s/b":{"dependencies":{"a":"1"}},
		"node_modules/dev":{}}}`))
	if err != nil || len(need) != 2 {
		t.Fatalf("got %v, %v", need, err)
	}
	if _, err := runtimePackages([]byte(`{"packages":{"apps/client":{"dependencies":{"gone":"1"}}}}`)); err == nil {
		t.Fatal("missing entry accepted")
	}
}
