package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

const privateHost = "127.0.0.1:18611"
const origin = "http://" + privateHost

var errBridge = errors.New("bridge unavailable")

// Only fixed commands are accepted by the host. There is no shell or socket forwarding.
func connect(ctx context.Context) (*ssh.Client, error) {
	dir := os.Getenv("MUSE_POOL_DIR")
	if dir == "" {
		dir = "/opt/cpa-muse"
	}
	if !filepath.IsAbs(dir) {
		return nil, errBridge
	}
	read := func(name string) []byte { b, _ := os.ReadFile(filepath.Join(dir, name)); return b }
	var settings struct{ User string }
	if json.Unmarshal(read("backend.json"), &settings) != nil || settings.User == "" {
		return nil, errBridge
	}
	signer, e := ssh.ParsePrivateKey(read("identity"))
	if e != nil {
		return nil, errBridge
	}
	host, _, _, _, e := ssh.ParseAuthorizedKey(read("host.pub"))
	if e != nil {
		return nil, errBridge
	}
	choices := []string{host.Type()}
	if host.Type() == ssh.KeyAlgoRSA {
		choices = []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	}
	cfg := &ssh.ClientConfig{User: settings.User, HostKeyCallback: ssh.FixedHostKey(host), HostKeyAlgorithms: choices, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}}
	target := "host.docker.internal:22"
	d := net.Dialer{Timeout: 7 * time.Second}
	raw, e := d.DialContext(ctx, "tcp", target)
	if e != nil {
		return nil, errBridge
	}
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	defer stop()
	raw.SetDeadline(time.Now().Add(12 * time.Second))
	c, ch, r, e := ssh.NewClientConn(raw, target, cfg)
	if e != nil {
		raw.Close()
		return nil, errBridge
	}
	raw.SetDeadline(time.Time{})
	return ssh.NewClient(c, ch, r), nil
}

type row struct {
	Label     string   `json:"label"`
	Revision  string   `json:"revision"`
	State     string   `json:"state"`
	Enabled   bool     `json:"enabled"`
	Verified  bool     `json:"verified"`
	Day       int      `json:"day"`
	Used      *float64 `json:"used"`
	ExtraLeft *int64   `json:"extraLeft"`
	ExtraUsed *float64 `json:"extraUsed"`
	Checked   *int64   `json:"checked"`
	Reset     string   `json:"reset"`
	Until     *int64   `json:"until"`
	Reason    string   `json:"reason"`
}
type snapshot struct {
	Accounts []row `json:"accounts"`
	AsOf     int64 `json:"asOf"`
	Running  int   `json:"running"`
	Queued   int   `json:"queued"`
	Capacity int   `json:"capacity"`
	Timeout  int   `json:"timeout"`
}

func accountCommand(ctx context.Context, command string) response {
	client, err := connect(ctx)
	if err != nil {
		return fail(503)
	}
	defer client.Close()
	stop := context.AfterFunc(ctx, func() { client.Close() })
	defer stop()
	sess, err := client.NewSession()
	if err != nil {
		return fail(503)
	}
	defer sess.Close()
	out, err := sess.Output(command)
	if err != nil || len(out) > 128<<10 {
		return fail(409)
	}
	var pool snapshot
	if json.Unmarshal(out, &pool) != nil || pool.Accounts == nil || len(pool.Accounts) > 99 || pool.AsOf <= 0 {
		return fail(502)
	}
	for _, a := range pool.Accounts {
		if !label.MatchString(a.Label) || !revision.MatchString(a.Revision) {
			return fail(502)
		}
	}
	clean, err := json.Marshal(pool)
	if err != nil {
		return fail(502)
	}
	return payload(clean)
}

// Bridge a single HTTP or remote display session. Closing the HTTP connection
// releases the SSH client immediately, including a blocked pipe reader.
type pipeConn struct {
	net.Conn
	remote net.Conn
	client *ssh.Client
	once   sync.Once
}

func (p *pipeConn) Close() error {
	p.once.Do(func() { p.Conn.Close(); p.remote.Close(); p.client.Close() })
	return nil
}
func dialPortal(ctx context.Context, _, _ string) (net.Conn, error) {
	client, e := connect(ctx)
	if e != nil {
		return nil, errBridge
	}
	stop := context.AfterFunc(ctx, func() { client.Close() })
	defer stop()
	sess, e := client.NewSession()
	if e != nil {
		client.Close()
		return nil, errBridge
	}
	l, r := net.Pipe()
	p := &pipeConn{Conn: l, remote: r, client: client}
	sess.Stdin = r
	sess.Stdout = r
	if e = sess.Start("portal"); e != nil {
		p.Close()
		return nil, errBridge
	}
	go func() { _ = sess.Wait(); _ = p.Close() }()
	return p, nil
}

type windowState struct {
	Owner   string
	Expires time.Time
	Display *screen
}
type registry struct {
	sync.Mutex
	windows map[string]*windowState
}

var displays = registry{windows: map[string]*windowState{}}

func (reg *registry) owner(id string) string {
	reg.Lock()
	defer reg.Unlock()
	w := reg.windows[id]
	if w == nil || time.Now().After(w.Expires) {
		return ""
	}
	return w.Owner
}
func (reg *registry) remember(id, value string) {
	reg.Lock()
	defer reg.Unlock()
	if old := reg.windows[id]; old != nil && old.Display != nil {
		old.Display.close()
	}
	if len(reg.windows) >= 96 {
		return
	}
	rec := &windowState{Owner: value, Expires: time.Now().Add(30 * time.Minute)}
	reg.windows[id] = rec
	time.AfterFunc(30*time.Minute, func() {
		reg.Lock()
		defer reg.Unlock()
		if reg.windows[id] == rec {
			if rec.Display != nil {
				rec.Display.close()
			}
			delete(reg.windows, id)
		}
	})
}
func (reg *registry) shutdown() {
	reg.Lock()
	defer reg.Unlock()
	for id, rec := range reg.windows {
		if rec.Display != nil {
			rec.Display.close()
		}
		delete(reg.windows, id)
	}
}
func portal(ctx context.Context, id, op, name string) response {
	owner := displays.owner(id)
	if op != "status" && owner == "" {
		return fail(428)
	}
	fields := map[string]any{"name": name}
	if op == "status" {
		fields = map[string]any{"refresh": true}
	}
	raw, _ := json.Marshal(fields)
	req, _ := http.NewRequestWithContext(ctx, "POST", origin+"/api/"+op, bytes.NewReader(raw))
	req.Header.Set("Origin", origin)
	req.Header.Set("X-Muse-UI", "1")
	req.Header.Set("Content-Type", "application/json")
	if owner != "" {
		req.AddCookie(&http.Cookie{Name: "musePortal", Value: owner})
	}
	tr := &http.Transport{DialContext: dialPortal, DisableKeepAlives: true, DisableCompression: true, ResponseHeaderTimeout: 35 * time.Second}
	res, e := tr.RoundTrip(req)
	if e != nil {
		return fail(502)
	}
	defer res.Body.Close()
	b, e := io.ReadAll(io.LimitReader(res.Body, 128<<10))
	if e != nil || res.StatusCode != 200 || !json.Valid(b) {
		return fail(502)
	}
	if op == "status" {
		for _, c := range res.Cookies() {
			if c.Name == "musePortal" && c.Value != "" {
				displays.remember(id, c.Value)
			}
		}
		var state struct {
			Online bool              `json:"online"`
			Rooms  map[string]string `json:"rooms"`
			Jobs   map[string]string `json:"jobs"`
		}
		if json.Unmarshal(b, &state) != nil {
			return fail(502)
		}
		b, _ = json.Marshal(state)
	} else {
		var result struct {
			OK     bool   `json:"ok"`
			Reason string `json:"reason"`
		}
		if json.Unmarshal(b, &result) != nil {
			return fail(502)
		}
		if result.OK && (op == "confirm" || op == "cancel") {
			displays.stopRoom(id, name)
		}
		b, _ = json.Marshal(result)
	}
	return payload(b)
}
