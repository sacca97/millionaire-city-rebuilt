package web

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// segments is the one guard for every URL path that names a file below a root. It refuses NUL, "." and "..".
// The archived assets take "\" as a separator; the strict form (built client) refuses it, and ":" too.
func segments(rel string, strict bool) ([]string, bool) {
	if strings.ContainsRune(rel, 0) || (strict && strings.ContainsAny(rel, `\:`)) {
		return nil, false
	}
	parts := strings.FieldsFunc(rel, func(r rune) bool { return r == '/' || r == '\\' })
	for _, p := range parts {
		if p == "." || p == ".." {
			return nil, false
		}
	}
	if len(parts) > 0 && !filepath.IsLocal(filepath.Join(parts...)) {
		return nil, false
	}
	return parts, true
}

func under(root string, parts []string) string {
	return filepath.Join(append([]string{root}, parts...)...)
}

var mimeTypes = map[string]string{
	".html": "text/html; charset=UTF-8", ".htm": "text/html; charset=UTF-8", ".css": "text/css; charset=UTF-8",
	".txt": "text/plain; charset=UTF-8", ".js": "application/javascript; charset=UTF-8", ".mjs": "application/javascript; charset=UTF-8",
	".json": "application/json; charset=UTF-8", ".map": "application/json; charset=UTF-8", ".xml": "application/xml",
	".swf": "application/x-shockwave-flash", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
	".webp": "image/webp", ".svg": "image/svg+xml", ".ico": "image/x-icon", ".mp3": "audio/mpeg", ".ogg": "audio/ogg",
	".wav": "audio/wav", ".woff": "application/font-woff", ".woff2": "font/woff2", ".ttf": "application/x-font-ttf",
	".flv": "video/x-flv", ".mp4": "video/mp4", ".wasm": "application/wasm",
}

func mimeFor(path string) string {
	if t := mimeTypes[strings.ToLower(filepath.Ext(path))]; t != "" {
		return t
	}
	return "application/octet-stream"
}

func etag(size int64, modified time.Time, suffix string) string {
	return fmt.Sprintf(`W/"%x-%x%s"`, size, modified.UnixMilli(), suffix)
}

// sendFile serves one file with validators and ranges; contentType "" means by extension. Missing file: empty 404.
func sendFile(w http.ResponseWriter, r *http.Request, path, cacheControl, contentType string) {
	f, err := os.Open(path)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if contentType == "" {
		contentType = mimeFor(path)
	}
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Cache-Control", cacheControl)
	h.Set("ETag", etag(info.Size(), info.ModTime(), ""))
	http.ServeContent(w, r, "", info.ModTime(), f)
}

func redirectToDir(w http.ResponseWriter, r *http.Request) {
	// A location starting with "//" would name another host.
	location := "/" + strings.TrimLeft(r.URL.EscapedPath(), "/") + "/"
	if r.URL.RawQuery != "" {
		location += "?" + r.URL.RawQuery
	}
	h := w.Header()
	h.Set("Location", location)
	h.Set("Content-Security-Policy", "default-src 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	reply(w, http.StatusMovedPermanently, "text/html; charset=UTF-8", htmlPage("Redirecting", "Redirecting to "+escapeHTML(location)))
}

// serveStatic is express.static with fallthrough: false means nothing was written.
func serveStatic(w http.ResponseWriter, r *http.Request, root, rel string, extensions []string) bool {
	parts, ok := segments(rel, false)
	if !ok {
		return false
	}
	target := under(root, parts)
	slash := strings.HasSuffix(rel, "/")
	if info, err := os.Stat(target); err == nil && info.IsDir() {
		if !strings.HasSuffix(r.URL.Path, "/") {
			redirectToDir(w, r)
			return true
		}
		target, slash, extensions = filepath.Join(target, "index.html"), false, nil
	}
	if slash {
		return false
	}
	candidates := []string{target}
	for _, ext := range extensions {
		candidates = append(candidates, target+"."+ext)
	}
	i := slices.IndexFunc(candidates, isFile)
	if i < 0 {
		return false
	}
	sendFile(w, r, candidates[i], "public, max-age=0", "")
	return true
}

// asset serves an archived game file, matching names without regard to case.
func (a *app) asset(w http.ResponseWriter, r *http.Request, rel string) bool {
	parts, ok := segments(rel, false)
	if !ok || len(parts) == 0 {
		return false
	}
	root := a.cfg.mcityDir()
	current := root
	for _, part := range parts {
		next := filepath.Join(current, part)
		if _, err := os.Stat(next); err != nil {
			entries, _ := os.ReadDir(current)
			i := slices.IndexFunc(entries, func(e os.DirEntry) bool { return strings.EqualFold(e.Name(), part) })
			if i < 0 {
				return false
			}
			next = filepath.Join(current, entries[i].Name())
		}
		current = next
	}
	if !isFile(current) {
		return false
	}
	if current != under(root, parts) {
		log.Printf("[mcity] Resolved asset case mismatch: %s", r.URL.RequestURI())
	}
	sendFile(w, r, current, "public, max-age=86400", "")
	return true
}

// Some art was never archived: these stand in for the missing files of a Datas folder.
var fallbacks = []struct {
	dir        string
	extensions []string
	file       string
}{
	{"feed", []string{".jpg", ".jpeg"}, "new_feed_upgrades_0.jpg"},
	{"feed", []string{".png"}, "newitemimage.png"},
	{"Assets/items/CommerceTypes/icons", []string{".png"}, "commerce_bank.png"},
	{"Assets/missions/icons", []string{".png"}, "build.png"},
	{"Assets/items/CommerceTypes", []string{".swf"}, "common.swf"},
}

func (a *app) fallback(w http.ResponseWriter, r *http.Request) bool {
	for _, f := range fallbacks {
		name, ok := param(r.URL.Path, "/mcity/0.501/datas/"+f.dir+"/")
		name = baseName(name)
		if !ok || !slices.Contains(f.extensions, strings.ToLower(filepath.Ext(name))) {
			continue
		}
		parts, ok := segments(name, false)
		substitute := a.cfg.dataPath(f.dir, f.file)
		if !ok || isFile(under(a.cfg.dataPath(f.dir), parts)) || !isFile(substitute) {
			return false
		}
		log.Printf("[mcity] Missing art: %s; serving %s", r.URL.RequestURI(), f.file)
		sendFile(w, r, substitute, "public, max-age=0", "")
		return true
	}
	return false
}
