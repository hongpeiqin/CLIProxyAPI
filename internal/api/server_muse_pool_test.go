package api

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/ssh"
)

const poolFixture = `{"asOf":20,"capacity":2,"running":1,"queued":8,"live":true,"internal":"unlisted","accounts":[{"label":"Muse-01","state":"ready","enabled":true,"verified":true,"day":1,"used":0,"reason":"other","internal":"unlisted"}]}`

func museTestRouter(m *museManager) *gin.Engine {
	r := gin.New()
	g := r.Group("/v8/management")
	g.Use(func(c *gin.Context) {
		if c.GetHeader("X-Test-Access") != "granted" {
			c.AbortWithStatus(http.StatusUnauthorized)
		}
	})
	m.routes(g)
	return r
}

func museRequest(r http.Handler, method, path string, permitted bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/v8/management/muse/accounts"+path, nil)
	if permitted {
		req.Header.Set("X-Test-Access", "granted")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestMuseManagementAllowList(t *testing.T) {
	calls := []string{}
	m := &museManager{mode: "local", run: func(_ context.Context, action string) ([]byte, error) {
		calls = append(calls, action)
		return []byte(poolFixture), nil
	}}
	r := museTestRouter(m)
	for _, tc := range []struct {
		method, path string
		allowed      bool
		status       int
		action       string
	}{
		{"GET", "", false, 401, ""},
		{"POST", "/Muse-01/quota", false, 401, ""},
		{"POST", "/Muse-00/pause", true, 400, ""},
		{"POST", "/Muse-01%27/pause", true, 400, ""},
		{"POST", "/Muse-01/delete", true, 400, ""},
		{"POST", "/Muse-01/reset", true, 400, ""},
		{"POST", "/Muse-01/resume", true, 200, "resume Muse-01"},
		{"POST", "/Muse-99/pause", true, 200, "pause Muse-99"},
		{"POST", "/Muse-08/quota", true, 200, "quota Muse-08"},
		{"GET", "", true, 200, "list"},
	} {
		calls = nil
		w := museRequest(r, tc.method, tc.path, tc.allowed)
		if w.Code != tc.status || strings.Join(calls, ",") != tc.action {
			t.Errorf("unexpected status or command for %s: %d", tc.path, w.Code)
		}
		if strings.Contains(w.Body.String(), "unlisted") || (w.Code == 200 && w.Header().Get("Cache-Control") != "no-store") {
			t.Error("projection or cache violation")
		}
	}
	m.edit.Lock()
	defer m.edit.Unlock()
	if w := museRequest(r, "POST", "/Muse-01/quota", true); w.Code != http.StatusConflict {
		t.Error("concurrent changes must be rejected")
	}
}

func TestMuseSnapshotAndDisable(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CPA_MUSE_DIR", dir)
	t.Setenv("CPA_MUSE_MODE", "snapshot")
	for _, file := range []string{"snapshot.json", "management.html"} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(poolFixture), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r := museTestRouter(museSettings())
	if musePanelFile() != filepath.Join(dir, "management.html") {
		t.Error("custom panel not selected")
	}
	if w := museRequest(r, "GET", "", true); w.Code != 200 || !strings.Contains(w.Body.String(), `"live":false`) {
		t.Error("snapshot presented as live")
	}
	if w := museRequest(r, "POST", "/Muse-01/pause", true); w.Code != 409 {
		t.Error("snapshot permits changes")
	}
	t.Setenv("CPA_MUSE_MODE", "")
	if w := museRequest(museTestRouter(museSettings()), "GET", "", true); w.Code != 404 || musePanelFile() != "" {
		t.Error("module off should restore the stock panel and routes")
	}
}

func TestMuseBadResponse(t *testing.T) {
	for _, input := range []string{
		"internal",
		strings.Replace(poolFixture, "Muse-01", "private", 1),
		strings.Replace(poolFixture, "ready", "unknown", 1),
		strings.Replace(poolFixture, `"used":0`, `"used":102`, 1),
		strings.Replace(poolFixture, `"other"`, `"private"`, 1),
		strings.Repeat("x", 129*1024),
	} {
		m := &museManager{mode: "local", run: func(context.Context, string) ([]byte, error) { return []byte(input), nil }}
		w := museRequest(museTestRouter(m), "GET", "", true)
		if w.Code != 502 || strings.Contains(w.Body.String(), "private") || strings.Contains(w.Body.String(), "internal") {
			t.Error("malformed response exposed")
		}
	}
}

func TestMusePinNegotiation(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal("fixture generation failed")
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal("fixture signer failed")
	}
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal("fixture generation failed")
	}
	pinned, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal("fixture host failed")
	}
	cfg := museSSHConfig("test", pinned, signer)
	if len(cfg.HostKeyAlgorithms) != 1 || cfg.HostKeyAlgorithms[0] != ssh.KeyAlgoED25519 {
		t.Fatal("unexpected host negotiation")
	}
	peer := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 22}
	if cfg.HostKeyCallback("pool", peer, pinned) != nil || cfg.HostKeyCallback("pool", peer, signer.PublicKey()) == nil {
		t.Fatal("host verification failure")
	}
}

func TestMuseRemovalConfirmation(t *testing.T) {
	calls := 0
	r := museTestRouter(&museManager{mode: "restricted", run: func(_ context.Context, action string) ([]byte, error) {
		calls++
		if action != "remove Muse-23 0000000000000000" {
			t.Error("unexpected action")
		}
		return []byte(poolFixture), nil
	}})
	for _, row := range []struct {
		body   string
		status int
	}{
		{"{}", 400},
		{`{"confirm":"Muse-24","revision":"0000000000000000"}`, 400},
		{`{"confirm":"Muse-23","revision":"0000000000000000"}`, 200},
	} {
		req := httptest.NewRequest("POST", "/v8/management/muse/accounts/Muse-23/remove", strings.NewReader(row.body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-Access", "granted")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != row.status {
			t.Errorf("bad confirmation response %d", w.Code)
		}
	}
	if calls != 1 {
		t.Error("unexpected number of removals")
	}
}

func TestMusePortalGuard(t *testing.T) {
	t.Setenv("CPA_MUSE_LOGIN", "1")
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "web"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "web", "index.html"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	m := &museManager{mode: "restricted", dir: dir}
	m.portalRoutes(r.Group("/v8/management"), r, func(c *gin.Context) { c.Next() })
	post := httptest.NewRequest("POST", "http://pool/v8/management/muse/login", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, post)
	if w.Code != 403 {
		t.Fatal("missing origin accepted")
	}
	post.Header.Set("Origin", "http://pool")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, post)
	if w.Code != 200 || len(w.Result().Cookies()) != 1 {
		t.Fatal("login window unavailable")
	}
	grant := w.Result().Cookies()[0]
	if !grant.HttpOnly || grant.Path != "/muse-login/" || grant.SameSite != http.SameSiteStrictMode {
		t.Error("incorrect cookie scope")
	}
	get := httptest.NewRequest("GET", "http://pool/muse-login/", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, get)
	if w.Code != 401 {
		t.Fatal("open login window")
	}
	get.AddCookie(grant)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, get)
	if w.Code != 200 || w.Body.String() != "test" {
		t.Error("login page unavailable")
	}
	for _, path := range []string{"identity", "host.pub", "../identity", "api/test"} {
		req := httptest.NewRequest("GET", "http://pool/muse-login/"+path, nil)
		req.AddCookie(grant)
		w = httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code < 400 {
			t.Fatal("unlisted asset served")
		}
	}
}

func TestMuseMuxOrigin(t *testing.T) {
	r := httptest.NewRequest("POST", "http://pool/muse-login/api/status", nil)
	r.TLS = &tls.ConnectionState{}
	r.Header.Set("Origin", "http://pool")
	if !samePortalOrigin(r) || portalTLS(r) {
		t.Fatal("plain mux connection mistaken for TLS")
	}
	r.TLS.HandshakeComplete = true
	if samePortalOrigin(r) || !portalTLS(r) {
		t.Fatal("plaintext origin accepted on TLS")
	}
	r.Header.Set("Origin", "https://pool")
	if !samePortalOrigin(r) {
		t.Fatal("TLS origin rejected")
	}
	r.Header.Set("Origin", "https://other")
	if samePortalOrigin(r) {
		t.Fatal("foreign origin accepted")
	}
}

func TestMuseLocalScope(t *testing.T) {
	for _, bad := range []string{"javascript:alert(1)", "//foo", "https://bad.example/other", "http://u@demo.example", "https://example.test?a=b"} {
		if museUpstream(bad) != "" {
			t.Fatal("accepted invalid origin")
		}
	}
	if museUpstream("https://demo.example:443/") != "https://demo.example:443/management.html#/muse" {
		t.Fatal("bad navigation")
	}
	t.Setenv("CPA_MUSE_DEVICE", "Local")
	t.Setenv("CPA_MUSE_UPSTREAM", "")
	m := &museManager{mode: "socket", run: func(_ context.Context, action string) ([]byte, error) {
		return []byte(strings.Replace(poolFixture, `"live":true`, `"live":true,"device":"untrusted","upstream":"https://unknown.test"`, 1)), nil
	}}
	w := museRequest(museTestRouter(m), "GET", "", true)
	if w.Code != 200 || strings.Contains(w.Body.String(), "unknown.test") || !strings.Contains(w.Body.String(), `"device":"Local"`) {
		t.Fatal("invalid source")
	}
}
