package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/MoeForge/moego/regexp"
	"github.com/gin-gonic/gin"
)

const portalPrefix = "/muse-login/"
const portalCookie = "cpaMuseWindow"

var portalViewPath = regexp.MustCompile("^/api/view/Muse-(0[1-9]|[1-9][0-9])$")
var portalAsset = regexp.MustCompile("^/(index[.]html|styles[.]css|app[.]js|mark[.]svg|novnc/[a-zA-Z0-9_./-]+[.]js)$")

// A temporary, browser-specific grant is issued only by the authenticated
// management group. The portal cannot call the management API with this grant.
type musePortal struct {
	pool     *museManager
	mu       sync.Mutex
	sessions map[string]time.Time
}

func (m *museManager) portalRoutes(v8 *gin.RouterGroup, engine *gin.Engine, available gin.HandlerFunc) {
	if m == nil || (m.mode != "restricted" && m.mode != "socket") || os.Getenv("CPA_MUSE_LOGIN") != "1" {
		return
	}
	p := &musePortal{pool: m, sessions: make(map[string]time.Time)}
	v8.POST("/muse/login", p.grant)
	v8.DELETE("/muse/login", p.revoke)
	engine.GET(portalPrefix+"*resource", available, p.serve)
	engine.POST(portalPrefix+"*resource", available, p.serve)
}

// The protocol multiplexer also exposes a zero-valued TLS state on plaintext sockets.
func portalTLS(r *http.Request) bool {
	return r.TLS != nil && r.TLS.HandshakeComplete
}

func samePortalOrigin(r *http.Request) bool {
	scheme := "http"
	if portalTLS(r) {
		scheme = "https"
	}
	return r.Host != "" && r.Header.Get("Origin") == scheme+"://"+r.Host
}

func (p *musePortal) grant(c *gin.Context) {
	if !samePortalOrigin(c.Request) {
		c.AbortWithStatus(403)
		return
	}
	if _, err := os.Stat(filepath.Join(p.pool.dir, "web", "index.html")); err != nil {
		c.AbortWithStatus(503)
		return
	}
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		c.AbortWithStatus(500)
		return
	}
	id := hex.EncodeToString(b[:])
	p.mu.Lock()
	now := time.Now()
	for k, t := range p.sessions {
		if !now.Before(t) {
			delete(p.sessions, k)
		}
	}
	if len(p.sessions) >= 256 {
		p.mu.Unlock()
		c.AbortWithStatus(429)
		return
	}
	p.sessions[id] = now.Add(30 * time.Minute)
	p.mu.Unlock()
	http.SetCookie(c.Writer, &http.Cookie{Name: portalCookie, Value: id, Path: "/muse-login/", HttpOnly: true, Secure: portalTLS(c.Request), SameSite: http.SameSiteStrictMode, MaxAge: 1800})
	c.Header("Cache-Control", "no-store")
	c.JSON(200, gin.H{"ok": true})
}

func (p *musePortal) revoke(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{Name: portalCookie, Path: portalPrefix, HttpOnly: true, Secure: portalTLS(c.Request), SameSite: http.SameSiteStrictMode, MaxAge: -1})
	c.Status(204)
}

// A single request uses a single forced SSH command. It can only reach the
// private login socket, never a user-supplied network destination.
func (p *musePortal) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	if p.pool.mode == "socket" {
		return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(museSocketDir, "portal.sock"))
	}
	client, err := p.pool.connect(ctx)
	if err != nil {
		return nil, errMuse
	}
	s, err := client.NewSession()
	if err != nil {
		_ = client.Close()
		return nil, errMuse
	}
	local, remote := net.Pipe()
	s.Stdin = remote
	s.Stdout = remote
	if err = s.Start("portal"); err != nil {
		_ = remote.Close()
		_ = local.Close()
		_ = client.Close()
		return nil, errMuse
	}
	go func() {
		_ = s.Wait()
		_ = remote.Close()
		_ = client.Close()
	}()
	return local, nil
}

func (p *musePortal) serve(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("X-Frame-Options", "SAMEORIGIN")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("Content-Security-Policy", "default-src 'self'; script-src 'self'; connect-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'")
	key, _ := c.Cookie(portalCookie)
	p.mu.Lock()
	valid := time.Now().Before(p.sessions[key])
	p.mu.Unlock()
	if !valid {
		c.AbortWithStatus(401)
		return
	}
	path := c.Param("resource")
	if path == "/" {
		path = "/index.html"
	}
	if c.Request.Method == "GET" && portalAsset.MatchString(path) && !strings.Contains(path, "..") {
		c.File(filepath.Join(p.pool.dir, "web", strings.TrimPrefix(path, "/")))
		return
	}
	if !samePortalOrigin(c.Request) {
		c.AbortWithStatus(403)
		return
	}
	isWS := c.Request.Method == "GET" && portalViewPath.MatchString(path) && strings.EqualFold(c.GetHeader("Upgrade"), "websocket")
	if !isWS {
		if c.Request.Method != "POST" || c.GetHeader("X-Muse-UI") != "1" || c.ContentType() != "application/json" || c.Request.ContentLength < 1 || c.Request.ContentLength > 240 {
			c.AbortWithStatus(400)
			return
		}
		switch path {
		case "/api/status", "/api/start", "/api/home", "/api/confirm", "/api/cancel":
		default:
			c.AbortWithStatus(404)
			return
		}
	}
	owner, _ := c.Request.Cookie("musePortal")
	proxy := httputil.ReverseProxy{
		Transport: &http.Transport{DialContext: p.dial, DisableKeepAlives: true, DisableCompression: true},
		Rewrite: func(q *httputil.ProxyRequest) {
			const internal = "127.0.0.1:18611"
			q.Out.URL.Scheme = "http"
			q.Out.URL.Host = internal
			q.Out.Host = internal
			q.Out.URL.Path = path
			q.Out.URL.RawPath = ""
			q.Out.URL.RawQuery = ""
			h := make(http.Header)
			h.Set("Origin", "http://"+internal)
			if isWS {
				for _, name := range []string{"Sec-WebSocket-Key", "Sec-WebSocket-Version", "Sec-WebSocket-Protocol"} {
					h.Set(name, q.In.Header.Get(name))
				}
				h.Set("Connection", "Upgrade")
				h.Set("Upgrade", "websocket")
			} else {
				h.Set("Content-Type", "application/json")
				h.Set("X-Muse-UI", "1")
			}
			q.Out.Header = h
			if owner != nil {
				q.Out.AddCookie(&http.Cookie{Name: "musePortal", Value: owner.Value})
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			cookies := resp.Cookies()
			resp.Header.Del("Set-Cookie")
			resp.Header.Del("Content-Security-Policy")
			resp.Header.Del("X-Frame-Options")
			for _, v := range cookies {
				if v.Name == "musePortal" {
					v.Path = portalPrefix + "api/"
					v.HttpOnly = true
					v.SameSite = http.SameSiteStrictMode
					v.MaxAge = 1800
					v.Secure = portalTLS(c.Request)
					resp.Header.Add("Set-Cookie", v.String())
				}
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, _ error) { w.WriteHeader(502) },
	}
	proxy.ServeHTTP(c.Writer, c.Request)
}
