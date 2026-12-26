package web

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

var textTypes = []string{".js", ".mjs", ".css", ".json", ".html", ".svg", ".txt", ".xml"}

// clientStatic serves the built client.
type clientStatic struct {
	root  string
	cache sync.Map // file path -> gzipped
}

type gzipped struct {
	modified time.Time
	body     []byte
}

func clientCacheControl(rel string) string {
	switch {
	case strings.HasPrefix(rel, "/assets/"): // hashed names
		return "public, max-age=31536000, immutable"
	case rel == "/index.html" || rel == "/":
		return "no-cache"
	}
	return "public, max-age=86400"
}

func (c *clientStatic) file(rel string) (string, bool) {
	parts, ok := segments(rel, true)
	return under(c.root, parts), ok
}

func (c *clientStatic) serve(w http.ResponseWriter, r *http.Request) bool {
	rel := r.URL.Path
	// An image may exist only in its optimised WebP form.
	if strings.HasSuffix(strings.ToLower(rel), ".png") &&
		slices.ContainsFunc([]string{"/gui/", "/ground/", "/sprites/"}, func(p string) bool { return strings.HasPrefix(rel, p) }) {
		if file, ok := c.file(rel); ok && !isFile(file) {
			webp := rel[:len(rel)-4] + ".webp"
			if other, ok := c.file(webp); ok && isFile(other) {
				rel = webp
			}
		}
	}
	if c.compressed(w, r, rel) {
		return true
	}
	target, ok := c.file(rel)
	if !ok {
		return false
	}
	if info, err := os.Stat(target); err == nil && info.IsDir() {
		if !strings.HasSuffix(r.URL.Path, "/") {
			redirectToDir(w, r)
			return true
		}
		target = filepath.Join(target, "index.html")
		rel = strings.TrimSuffix(rel, "/") + "/index.html"
	}
	if !isFile(target) {
		return false
	}
	sendFile(w, r, target, clientCacheControl(rel), "")
	return true
}

func accepts(header, encoding string) bool {
	return slices.Contains(strings.FieldsFunc(header, func(r rune) bool {
		return !(r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z')
	}), encoding)
}

// compressed answers text files with a .br or .gz sibling, or gzips them once per modification time.
func (c *clientStatic) compressed(w http.ResponseWriter, r *http.Request, rel string) bool {
	if rel == "/" {
		rel = "/index.html"
	}
	file, ok := c.file(rel)
	if !ok || !slices.Contains(textTypes, path.Ext(rel)) {
		return false
	}
	info, err := os.Stat(file)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	accept := r.Header.Get("Accept-Encoding")
	var encoding string
	var body []byte
	switch {
	case accepts(accept, "br") && isFile(file+".br"):
		encoding = "br"
		body, err = os.ReadFile(file + ".br")
	case accepts(accept, "gzip") && isFile(file+".gz"):
		encoding = "gzip"
		body, err = os.ReadFile(file + ".gz")
	case accepts(accept, "gzip"):
		encoding = "gzip"
		body, err = c.gzip(file, info.ModTime())
	default:
		return false
	}
	if err != nil {
		return false
	}
	tag := etag(info.Size(), info.ModTime(), "-"+encoding)
	h := w.Header()
	h.Set("Vary", "Accept-Encoding")
	h.Set("ETag", tag)
	h.Set("Content-Encoding", encoding)
	h.Set("Content-Type", strings.Replace(mimeFor(file), "UTF-8", "utf-8", 1))
	h.Set("Cache-Control", clientCacheControl(rel))
	if r.Header.Get("If-None-Match") == tag {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.Write(body)
	return true
}

func (c *clientStatic) gzip(file string, modified time.Time) ([]byte, error) {
	if v, ok := c.cache.Load(file); ok && v.(gzipped).modified.Equal(modified) {
		return v.(gzipped).body, nil
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	if _, err := z.Write(raw); err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	c.cache.Store(file, gzipped{modified, buf.Bytes()})
	return buf.Bytes(), nil
}
