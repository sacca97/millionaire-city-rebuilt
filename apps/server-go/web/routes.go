package web

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"mcity/jsn"
)

const bodyLimit = 5 * 1024 * 1024

const (
	plainType = "text/plain; charset=utf-8"
	xmlType   = "application/xml; charset=utf-8"
	htmlType  = "text/html; charset=utf-8"
	jsonType  = "application/json; charset=utf-8"
)

var (
	//go:embed static/npc-friends.js
	npcFriendsJS string
	//go:embed static/splash.swf
	splashSWF []byte

	healthChallenge = regexp.MustCompile(`^[0-9a-f]{64}$`)

	escapeHTML = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;").Replace
)

// ServeHTTP matches routes like Express did: case-insensitive, one trailing slash ignored, first match wins.
// There is no ServeMux because it rewrites paths with ".." before a handler sees them.
func (a *app) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	route := routeOf(r.URL.Path)
	get := r.Method == http.MethodGet || r.Method == http.MethodHead
	post := r.Method == http.MethodPost

	switch {
	case route == "/health" && get:
		a.health(w, r)
	case route == "/event/track":
		reply(w, http.StatusOK, plainType, "ok")
	case route == "/local/profile" && get:
		a.getProfile(w)
	case route == "/local/profile" && post:
		a.postProfile(w, r)
	case route == "/local/resources" && get:
		a.getResources(w)
	case route == "/local/resources/adjust" && post:
		a.adjustResources(w, r)
	case route == "/local/npc-friends.js" && get:
		w.Header().Set("Cache-Control", "no-store")
		reply(w, http.StatusOK, "application/javascript; charset=utf-8", npcFriendsJS)
	case route == "/local/npc-invest" && post:
		a.npcInvest(w)
	case route == "/local/profile-picture" && get:
		a.profilePicture(w, r)
	case route == "/launcher" && get:
		a.launcher(w, r)
	case route == "/client/dollars.private.swf" && get:
		file := filepath.Join(a.cfg.WorkspaceRoot, "generated", "client", "Dollars.private.swf")
		if !isFile(file) {
			file = a.cfg.dataPath("Dollars.swf")
		}
		sendFile(w, r, file, "public, max-age=0", "")
	case route == "/favicon.ico" && get:
		sendFile(w, r, filepath.Join(a.cfg.WorkspaceRoot, "apps", "desktop", "assets", "window-icon.ico"), "public, max-age=0", "image/x-icon")
	default:
		a.serveFiles(w, r, route, get)
	}
}

func (a *app) serveFiles(w http.ResponseWriter, r *http.Request, route string, get bool) {
	path := r.URL.Path
	if rel, ok := below(path, "/cbar"); ok && get {
		if serveStatic(w, r, filepath.Join(a.cfg.WorkspaceRoot, "assets", "cbar"), rel, []string{"htm", "html", "css", "png"}) {
			return
		}
	}
	if route == "/crossdomain.xml" && get {
		reply(w, http.StatusOK, xmlType, "<!DOCTYPE cross-domain-policy SYSTEM \"http://www.macromedia.com/xml/dtds/cross-domain-policy.dtd\">\n<cross-domain-policy>\n  <allow-access-from domain=\"*\" />\n</cross-domain-policy>")
		return
	}
	if get && a.generated(w, r, route) {
		return
	}
	if rel, ok := below(path, "/mcity/0.501"); ok {
		if get && (a.asset(w, r, rel) || a.fallback(w, r) || serveStatic(w, r, a.cfg.mcityDir(), rel, []string{"swf", "xml", "txt", "png", "jpg", "css", "js"})) {
			return
		}
		log.Printf("[mcity] Missing asset: %s", r.URL.RequestURI())
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if a.client != nil && get && a.client.serve(w, r) {
		return
	}
	if route == "/game" && r.Method == http.MethodPost {
		a.gameRequest(w, r)
		return
	}
	notFound(w, r)
}

// generated answers the GET routes whose content the server makes or picks itself.
func (a *app) generated(w http.ResponseWriter, r *http.Request, route string) bool {
	switch route {
	case "/mcity/0.501/datas/rules/tutorialhqpositions.xml":
		sendFile(w, r, filepath.Join(a.cfg.WorkspaceRoot, "assets", "recreations", "TutorialHQPositions.xml"), "public, max-age=0", "")
	case "/mcity/0.501/datas/userdata/fan.xml":
		reply(w, http.StatusOK, xmlType, `<fan value="2" bookmark="0" />`)
	case "/mcity/0.501/datas/userdata/giftslist.xml":
		reply(w, http.StatusOK, xmlType, "<giftsList />")
	case "/mcity/0.501/datas/userdata/checksendmail.xml", "/registration/register":
		a.submitVIPEmail(w)
	case "/mcity/0.501/datas/userdata/checkmail.html", "/registration/isconfirmed":
		a.vipEmailSubmitted(w)
	case "/mcity/0.501/datas/splash.swf":
		w.Header().Set("Content-Type", mimeFor("splash.swf"))
		w.Header().Set("Cache-Control", "public, max-age=0")
		w.Header().Set("ETag", etag(int64(len(splashSWF)), a.started, ""))
		http.ServeContent(w, r, "", a.started, bytes.NewReader(splashSWF))
	default:
		name, ok := param(r.URL.Path, "/mcity/0.501/datas/rules/")
		if !ok {
			return false
		}
		xml := a.patchedRules(baseName(name))
		if xml == "" {
			return false
		}
		w.Header().Set("Cache-Control", "public, max-age=3600")
		reply(w, http.StatusOK, xmlType, xml)
	}
	return true
}

func (a *app) health(w http.ResponseWriter, r *http.Request) {
	if a.cfg.LaunchSecret != "" {
		challenge := r.Header.Get("X-Mcity-Health-Challenge")
		if !healthChallenge.MatchString(challenge) {
			replyJSON(w, http.StatusBadRequest, jsn.Obj("ok", false))
			return
		}
		mac := hmac.New(sha256.New, []byte(a.cfg.LaunchSecret))
		mac.Write([]byte("mcity-health-v1:" + challenge))
		w.Header().Set("X-Mcity-Health-Proof", hex.EncodeToString(mac.Sum(nil)))
	}
	replyJSON(w, http.StatusOK, jsn.Obj("ok", true))
}

func routeOf(path string) string {
	route := strings.ToLower(path)
	if len(route) > 1 {
		route = strings.TrimRight(route, "/")
	}
	return route
}

// below is the path under a mount point (starting with "/").
func below(path, mount string) (string, bool) {
	if len(path) < len(mount) || !strings.EqualFold(path[:len(mount)], mount) {
		return "", false
	}
	switch rest := path[len(mount):]; {
	case rest == "":
		return "/", true
	case rest[0] == '/':
		return rest, true
	}
	return "", false
}

// param is the one segment that follows prefix.
func param(path, prefix string) (string, bool) {
	path = strings.TrimSuffix(path, "/")
	i := strings.LastIndexByte(path, '/') + 1
	return path[i:], i < len(path) && strings.EqualFold(path[:i], prefix)
}

func baseName(name string) string { return name[strings.LastIndexAny(name, `/\`)+1:] }

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func reply(w http.ResponseWriter, status int, contentType, body string) {
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	io.WriteString(w, body)
}

func replyJSON(w http.ResponseWriter, status int, v any) { reply(w, status, jsonType, jsn.Text(v)) }

// htmlPage is the shape of Express' error and redirect pages.
func htmlPage(title, message string) string {
	return "<!DOCTYPE html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n<title>" + title + "</title>\n</head>\n<body>\n<pre>" + message + "</pre>\n</body>\n</html>\n"
}

func errorPage(w http.ResponseWriter, status int, message string) {
	reply(w, status, htmlType, htmlPage("Error", message))
}

func notFound(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'")
	errorPage(w, http.StatusNotFound, "Cannot "+escapeHTML(r.Method)+" "+escapeHTML(r.URL.EscapedPath()))
}

// failed answers a failed save transaction.
func failed(w http.ResponseWriter, err error) {
	log.Printf("[mcity] Request failed: %v", err)
	errorPage(w, http.StatusInternalServerError, "Internal Server Error")
}

// readBody reads an urlencoded or JSON body; other content gives an empty object. On false the error is answered.
func readBody(w http.ResponseWriter, r *http.Request) (*jsn.Object, bool) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, bodyLimit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			errorPage(w, http.StatusRequestEntityTooLarge, "PayloadTooLargeError: request entity too large")
		} else {
			errorPage(w, http.StatusBadRequest, "BadRequestError: request aborted")
		}
		return nil, false
	}
	body := jsn.Obj()
	switch contentType := strings.ToLower(r.Header.Get("Content-Type")); {
	case strings.HasPrefix(contentType, "application/x-www-form-urlencoded"):
		form, _ := url.ParseQuery(string(raw)) // malformed pairs are left out
		for key, values := range form {
			if len(values) == 1 {
				body.Set(key, values[0])
				continue
			}
			list := jsn.Arr()
			for _, v := range values {
				list.Push(v)
			}
			body.Set(key, list)
		}
	case strings.Contains(contentType, "json") && len(bytes.TrimSpace(raw)) > 0:
		v, err := jsn.Parse(string(raw))
		switch v := v.(type) {
		case *jsn.Object:
			body = v
		case *jsn.Array:
		default:
			err = errors.New("not an object")
		}
		if err != nil {
			errorPage(w, http.StatusBadRequest, "SyntaxError: Unexpected token in JSON")
			return nil, false
		}
	}
	return body, true
}
