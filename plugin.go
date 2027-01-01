// Package main implements the CPA v1 management-only plugin contract.
package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	version  = "1.2.1"
	rootAPI  = "/v0/management/plugins/muse-pool/"
	resource = "/v0/resource/plugins/muse-pool/"
)

//go:embed web
var files embed.FS
var label = regexp.MustCompile("^Muse-(0[1-9]|[1-9][0-9])$")
var revision = regexp.MustCompile("^[a-f0-9]{16}$")
var windowID = regexp.MustCompile("^[a-f0-9]{32}$")
var mutation sync.Mutex
var routes = []string{"list", "change", "window", "attach", "read", "write", "detach"}

type request struct {
	Method, Path string
	Headers      http.Header
	Body         []byte
}
type response struct {
	StatusCode int
	Headers    http.Header
	Body       []byte
}

func rpcResult(value any) ([]byte, error) {
	data, e := json.Marshal(value)
	if e != nil {
		return nil, e
	}
	return okEnvelopeJSON(string(data))
}
func safeRPC(method string, input []byte) (out []byte, err error) {
	defer func() {
		if recover() != nil {
			out = nil
			err = errors.New("plugin error")
		}
	}()
	switch method {
	case "plugin.register", "plugin.reconfigure":
		return rpcResult(map[string]any{"schema_version": 6,
			"metadata":     map[string]any{"Name": "Muse 账号管理", "Version": version, "Author": "Muse Pool", "GitHubRepository": "https://github.com/hongpeiqin/CLIProxyAPI", "ConfigFields": []any{}},
			"capabilities": map[string]bool{"management_api": true}})
	case "management.register":
		r := []map[string]string{}
		for _, op := range routes {
			r = append(r, map[string]string{"Path": "/plugins/muse-pool/" + op, "Method": "POST"})
		}
		assets := []map[string]string{{"Path": "/open", "Menu": "Muse 账号", "Description": "专用账号、登录与额度"}}
		e := fs.WalkDir(files, "web", func(p string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if !d.IsDir() && publicType(p) != "" && p != "web/index.html" {
				assets = append(assets, map[string]string{"Path": strings.TrimPrefix(p, "web")})
			}
			return nil
		})
		if e != nil {
			return nil, e
		}
		return rpcResult(map[string]any{"routes": r, "resources": assets})
	case "management.handle":
		var req request
		if json.Unmarshal(input, &req) != nil {
			return rpcResult(fail(400))
		}
		return rpcResult(serve(req))
	default:
		return errorEnvelope("unknown_method", "not supported"), nil
	}
}

func publicType(p string) string {
	switch path.Ext(p) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".debian":
		return "text/plain; charset=utf-8"
	}
	return ""
}
func output(code int, typ string, b []byte) response {
	h := http.Header{}
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Type", typ)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; connect-src 'self'; base-uri 'none'; form-action 'none'")
	return response{code, h, b}
}
func fail(code int) response    { return output(code, "application/json", []byte(`{"ok":false}`)) }
func payload(b []byte) response { return output(200, "application/json", b) }
func ok() response              { return payload([]byte(`{"ok":true}`)) }
func binary(b []byte) response  { return output(200, "application/octet-stream", b) }

type action struct{ Op, Name, Confirm, Revision string }

func decode(raw []byte) (a action, valid bool) {
	if len(raw) > 320 {
		return
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&a) != nil || dec.Decode(new(any)) != io.EOF {
		return
	}
	valid = true
	return
}
func serve(q request) response {
	if q.Method == "GET" && strings.HasPrefix(q.Path, resource) {
		name := strings.TrimPrefix(q.Path, resource)
		if name == "open" {
			name = "index.html"
		}
		if !fs.ValidPath(name) || !strings.HasPrefix(name, "novnc/") && name != "index.html" && name != "app.js" && name != "session.js" && name != "channel.js" && name != "paste.js" && name != "style.css" {
			return fail(404)
		}
		data, e := files.ReadFile("web/" + name)
		if e != nil || publicType(name) == "" {
			return fail(404)
		}
		return output(200, publicType(name), data)
	}
	if q.Method != "POST" || !strings.HasPrefix(q.Path, rootAPI) {
		return fail(404)
	}
	if site := q.Headers.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return fail(403)
	}
	id := q.Headers.Get("X-Muse-Window")
	if !windowID.MatchString(id) {
		return fail(400)
	}
	op := strings.TrimPrefix(q.Path, rootAPI)
	ctx, cancel := context.WithTimeout(context.Background(), 110*time.Second)
	defer cancel()
	if op == "list" {
		if len(q.Body) > 2 {
			return fail(400)
		}
		return accountCommand(ctx, "list")
	}
	if op == "read" || op == "write" || op == "detach" {
		return displays.transfer(id, op, q)
	}
	a, valid := decode(q.Body)
	if !valid {
		return fail(400)
	}
	if op == "window" && a.Op == "status" && a.Name == "" {
		return portal(ctx, id, "status", "")
	}
	if !label.MatchString(a.Name) {
		return fail(400)
	}
	switch op {
	case "change":
		cmd := a.Op + " " + a.Name
		switch a.Op {
		case "remove":
			if a.Confirm != a.Name || !revision.MatchString(a.Revision) {
				return fail(400)
			}
			cmd += " " + a.Revision
		case "quota", "pause", "resume":
		default:
			return fail(400)
		}
		if !mutation.TryLock() {
			return fail(409)
		}
		defer mutation.Unlock()
		return accountCommand(ctx, cmd)
	case "window":
		switch a.Op {
		case "start", "home", "cancel", "confirm":
			if a.Op == "confirm" {
				if !mutation.TryLock() {
					return fail(409)
				}
				defer mutation.Unlock()
			}
			return portal(ctx, id, a.Op, a.Name)
		}
	case "attach":
		return displays.attach(id, a.Name)
	}
	return fail(400)
}
