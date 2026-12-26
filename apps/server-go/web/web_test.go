package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mcity/jsn"
)

func TestSegmentsRejectPathsThatLeaveTheRoot(t *testing.T) {
	// r.URL.Path is already decoded.
	for _, bad := range []string{
		"/../etc/passwd", "/../../home/u/x.json", "/gui/../../x.json", "/./index.html", `/..\..\x.png`,
		"/C:/Windows/win.ini", "/a\x00.json",
	} {
		if _, ok := segments(bad, true); ok {
			t.Errorf("strict: %q must be rejected", bad)
		}
	}
	for _, bad := range []string{"/../package.json", `/Datas\..\..\x`, "/Datas/./x", "/a\x00"} {
		if _, ok := segments(bad, false); ok {
			t.Errorf("assets: %q must be rejected", bad)
		}
	}
	if parts, ok := segments("/gui/a b.png", true); !ok || under("/srv", parts) != filepath.FromSlash("/srv/gui/a b.png") {
		t.Errorf("plain path: %v %v", parts, ok)
	}
	if parts, ok := segments(`Datas\rules`, false); !ok || len(parts) != 2 {
		t.Errorf("backslash separator: %v %v", parts, ok)
	}
}

func TestHostileRequestsStayBelowTheRoot(t *testing.T) {
	root := t.TempDir()
	dist := filepath.Join(root, "dist")
	if err := os.MkdirAll(dist, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "secret.json"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &app{cfg: Config{WorkspaceRoot: root}, client: &clientStatic{root: dist}}
	for _, target := range []string{
		"/%2e%2e/secret.json", "/..%5csecret.json", "/cbar/../../secret.json",
		"/mcity/0.501/..%2f..%2f..%2f..%2f..%2fsecret.json", "/mcity/0.501/Datas/../../../../../secret.json",
	} {
		w := httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
		if w.Code != http.StatusNotFound || w.Body.String() == "secret" {
			t.Errorf("%s: %d %q", target, w.Code, w.Body.String())
		}
	}
}

func TestSanitizeName(t *testing.T) {
	for in, want := range map[string]string{
		"  Big \t\n  Mayor\x01  ": "Big Mayor",
		"   ":                     "def",
		"a234567890123456789012345678901\U0001F600": "a234567890123456789012345678901",
	} {
		if got := sanitizeName(in, "def"); got != want {
			t.Errorf("%q -> %q", in, got)
		}
	}
}

func TestEnvelope(t *testing.T) {
	// The client's getChk; a non-BMP character counts as two units.
	if checksum("") != 317 || checksum("a") != 7388 || checksum("\U0001F600") != (23*317+0xD83D)*23+0xDE00 {
		t.Error("checksum")
	}
	want := `<commands><![CDATA[{"list":[{"_cmd":"ping","_dat":{}}],"_msgCount":-1,"_sync":1}]]></commands>`
	if got := envelope("cmdList", []any{packet("ping", jsn.Obj())}, -1, 1); !strings.Contains(got, want) {
		t.Error(got)
	}
}
