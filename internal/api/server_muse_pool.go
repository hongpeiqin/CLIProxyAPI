package api

import (
	"context"
	_ "embed"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/MoeForge/moego/regexp"
	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/ssh"
)

//go:embed muse_accounts.py
var museAdapter string

var museName = regexp.MustCompile("^Muse-(0[1-9]|[1-9][0-9])$")
var museRevision = regexp.MustCompile("^[a-f0-9]{16}$")
var museDate = regexp.MustCompile("^[0-9]{4}-[0-9]{2}-[0-9]{2}$")
var errMuse = errors.New("Muse pool unavailable")

// Keep the projection typed. No upstream messages, browser data or user-provided labels.
type museRow struct {
	ExtraLeft *int64   `json:"extraLeft"`
	ExtraUsed *float64 `json:"extraUsed"`
	Revision  string   `json:"revision,omitempty"`
	Label     string   `json:"label"`
	State     string   `json:"state"`
	Enabled   bool     `json:"enabled"`
	Verified  bool     `json:"verified"`
	Day       int      `json:"day"`
	Used      *float64 `json:"used"`
	Checked   *int64   `json:"checked"`
	Reset     string   `json:"reset"`
	Until     *int64   `json:"until"`
	Reason    string   `json:"reason"`
}

type musePool struct {
	Device   string    `json:"device,omitempty"`
	Upstream string    `json:"upstream,omitempty"`
	AsOf     int64     `json:"asOf"`
	Capacity int       `json:"capacity"`
	Running  int       `json:"running"`
	Queued   int       `json:"queued"`
	Timeout  int       `json:"timeout"`
	Live     bool      `json:"live"`
	Accounts []museRow `json:"accounts"`
}

func (p *musePool) valid() bool {
	if p.AsOf <= 0 || p.Capacity < 0 || p.Running < 0 || p.Queued < 0 || p.Timeout < 0 || p.Accounts == nil || len(p.Accounts) > 99 {
		return false
	}
	seen := map[string]bool{}
	for _, a := range p.Accounts {
		if (a.Revision != "" && !museRevision.MatchString(a.Revision)) || !museName.MatchString(a.Label) || seen[a.Label] || a.Day < 0 || (a.Used != nil && (*a.Used < 0 || *a.Used > 100)) || (a.Reset != "" && !museDate.MatchString(a.Reset)) {
			return false
		}
		if (a.ExtraLeft != nil && (*a.ExtraLeft < 0 || *a.ExtraLeft > 100000000000000)) || (a.ExtraUsed != nil && (*a.ExtraUsed < 0 || *a.ExtraUsed > 100)) {
			return false
		}
		seen[a.Label] = true
		switch a.State {
		case "ready", "busy", "paused", "cooling", "invalid", "duplicate", "pending":
		default:
			return false
		}
		switch a.Reason {
		case "weekly", "quota", "region", "timeout", "other":
		default:
			return false
		}
	}
	return true
}

type museManager struct {
	dir, mode string
	run       func(context.Context, string) ([]byte, error)
	edit      sync.Mutex
}

func museSettings() *museManager {
	m := &museManager{dir: os.Getenv("CPA_MUSE_DIR"), mode: os.Getenv("CPA_MUSE_MODE")}
	if !filepath.IsAbs(m.dir) {
		return nil
	}
	switch m.mode {
	case "snapshot":
		m.run = func(_ context.Context, action string) ([]byte, error) {
			if action != "list" {
				return nil, errMuse
			}
			return os.ReadFile(filepath.Join(m.dir, "snapshot.json"))
		}
	case "local":
		target := os.Getenv("CPA_MUSE_SSH_ALIAS")
		if target == "" || strings.HasPrefix(target, "-") || strings.ContainsAny(target, " \t\n\r") {
			return nil
		}
		m.run = func(ctx context.Context, action string) ([]byte, error) {
			cmd := exec.CommandContext(ctx, "/usr/bin/ssh", "-T", "-oBatchMode=yes", "-oStrictHostKeyChecking=yes", "-oClearAllForwardings=yes", "-oForwardAgent=no", "-oConnectTimeout=7", target, "/usr/bin/python3 -I -B - '"+action+"'")
			cmd.Stdin = strings.NewReader(museAdapter)
			return cmd.Output()
		}
	case "socket":
		m.run = m.socketAction
	case "restricted":
		m.run = m.restricted
	default:
		return nil
	}
	return m
}

// Request the algorithm of the pinned host key. An SSH server may advertise
// several valid keys, while the management client trusts exactly one of them.
func museSSHConfig(user string, host ssh.PublicKey, signer ssh.Signer) *ssh.ClientConfig {
	algorithms := []string{host.Type()}
	if host.Type() == ssh.KeyAlgoRSA {
		algorithms = []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	}
	return &ssh.ClientConfig{
		User:              user,
		HostKeyCallback:   ssh.FixedHostKey(host),
		HostKeyAlgorithms: algorithms,
		Auth:              []ssh.AuthMethod{ssh.PublicKeys(signer)},
	}
}

// In Docker only use a purpose-specific identity with a forced command on the pool host.
// Pin the host key. No agent, shell, interactive session or port forwarding.
func (m *museManager) connect(ctx context.Context) (*ssh.Client, error) {
	identity, err := os.ReadFile(filepath.Join(m.dir, "identity"))
	if err != nil {
		return nil, errMuse
	}
	signer, err := ssh.ParsePrivateKey(identity)
	if err != nil {
		return nil, errMuse
	}
	raw, err := os.ReadFile(filepath.Join(m.dir, "host.pub"))
	if err != nil {
		return nil, errMuse
	}
	host, _, _, _, err := ssh.ParseAuthorizedKey(raw)
	if err != nil {
		return nil, errMuse
	}
	user := os.Getenv("CPA_MUSE_USER")
	if user == "" {
		return nil, errMuse
	}
	cfg := museSSHConfig(user, host, signer)
	addr := os.Getenv("CPA_MUSE_ADDR")
	if hostname, port, err := net.SplitHostPort(addr); err != nil || hostname == "" || port == "" {
		return nil, errMuse
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, errMuse
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	cc, ch, rq, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		_ = conn.Close()
		return nil, errMuse
	}
	return ssh.NewClient(cc, ch, rq), nil
}

const museSocketDir = "/run/cpa-muse"

func (m *museManager) socketAction(ctx context.Context, action string) ([]byte, error) {
	// No browser or application process is needed when there are no local accounts.
	if action == "list" {
		if _, err := os.Stat(filepath.Join(museSocketDir, "empty")); err == nil {
			return json.Marshal(musePool{AsOf: time.Now().Unix(), Accounts: []museRow{}, Live: true})
		}
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(museSocketDir, "command.sock"))
	if err != nil {
		return nil, errMuse
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	_ = conn.SetDeadline(time.Now().Add(115 * time.Second))
	if _, err = io.WriteString(conn, action+"\n"); err != nil {
		return nil, errMuse
	}
	return io.ReadAll(io.LimitReader(conn, 128*1024+1))
}

func museUpstream(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return ""
	}
	return u.Scheme + "://" + u.Host + "/management.html#/muse"
}

func (m *museManager) restricted(ctx context.Context, action string) ([]byte, error) {
	client, err := m.connect(ctx)
	if err != nil {
		return nil, errMuse
	}
	stop := context.AfterFunc(ctx, func() { _ = client.Close() })
	defer stop()
	defer func() { _ = client.Close() }()
	session, err := client.NewSession()
	if err != nil {
		return nil, errMuse
	}
	defer func() { _ = session.Close() }()
	return session.Output(action)
}

func (m *museManager) routes(v8 *gin.RouterGroup) {
	if m == nil {
		return
	}
	v8.GET("/muse/accounts", m.handle)
	v8.POST("/muse/accounts/:label/:op", m.handle)
}

func (m *museManager) handle(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	action := "list"
	if c.Request.Method == http.MethodPost {
		label, op := c.Param("label"), c.Param("op")
		if !museName.MatchString(label) || (op != "quota" && op != "pause" && op != "resume" && op != "remove") {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		if m.mode == "snapshot" || !m.edit.TryLock() {
			c.AbortWithStatus(http.StatusConflict)
			return
		}
		defer m.edit.Unlock()
		action = op + " " + label
		if op == "remove" {
			var confirm struct {
				Label    string `json:"confirm"`
				Revision string `json:"revision"`
			}
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 256)
			if c.ContentType() != "application/json" || c.ShouldBindJSON(&confirm) != nil || confirm.Label != label || !museRevision.MatchString(confirm.Revision) {
				c.AbortWithStatus(http.StatusBadRequest)
				return
			}
			action += " " + confirm.Revision
		}
	}
	raw, err := m.run(c.Request.Context(), action)
	var pool musePool
	if err != nil || len(raw) > 128*1024 || json.Unmarshal(raw, &pool) != nil || !pool.valid() {
		c.AbortWithStatusJSON(http.StatusBadGateway, gin.H{"error": "Muse pool unavailable"})
		return
	}
	pool.Live = m.mode != "snapshot"
	pool.Device = ""
	if name := os.Getenv("CPA_MUSE_DEVICE"); regexp.MustCompile("^[A-Za-z0-9 ._-]{1,32}$").MatchString(name) {
		pool.Device = name
	}
	pool.Upstream = museUpstream(os.Getenv("CPA_MUSE_UPSTREAM"))
	c.JSON(http.StatusOK, pool)
}

func musePanelFile() string {
	if m := museSettings(); m != nil {
		file := filepath.Join(m.dir, "management.html")
		if st, err := os.Stat(file); err == nil && st.Mode().IsRegular() {
			return file
		}
	}
	return ""
}
