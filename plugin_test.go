package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestNoExecutor(t *testing.T) {
	for _, op := range []string{"plugin.register", "plugin.reconfigure"} {
		data, err := safeRPC(op, nil)
		if err != nil || strings.Contains(string(data), "executor") || !strings.Contains(string(data), "management_api") {
			t.Fatal("bad registration")
		}
	}
	raw, e := safeRPC("management.register", nil)
	var v struct {
		Result struct {
			Resources []struct{ Path, Menu string }
			Routes    []struct{ Path, Method string }
		}
	}
	if e != nil || json.Unmarshal(raw, &v) != nil || len(v.Result.Routes) != 7 {
		t.Fatal("registration")
	}
	menus := 0
	for _, r := range v.Result.Resources {
		if r.Menu != "" {
			menus++
		}
		p := resource + strings.TrimPrefix(r.Path, "/")
		resp := serve(request{Method: "GET", Path: p})
		if resp.StatusCode != 200 || len(resp.Body) == 0 {
			t.Errorf("broken asset %s", r.Path)
		}
	}
	if menus != 1 {
		t.Fatal("expected one plugin menu")
	}
	for _, r := range v.Result.Routes {
		if r.Method != "POST" || !strings.HasPrefix(r.Path, "/plugins/muse-pool/") {
			t.Fatal("unexpected capability")
		}
	}
}
func TestResourceIsolation(t *testing.T) {
	for _, name := range []string{"list", "window", "change", "read", "../bridge.go", "novnc/../../plugin.go", "backend.json", "novnc/../app.js"} {
		if serve(request{Method: "GET", Path: resource + name}).StatusCode != 404 {
			t.Errorf("bad route %s", name)
		}
	}
	res := serve(request{Method: "GET", Path: resource + "open"})
	if res.StatusCode != 200 || res.Headers.Get("X-Frame-Options") != "SAMEORIGIN" || strings.Contains(string(res.Body), "Muse-01") {
		t.Fatal("static resource exposes data")
	}
}
func TestInvalidChanges(t *testing.T) {
	id := strings.Repeat("a", 32)
	headers := http.Header{"X-Muse-Window": []string{id}}
	for _, body := range []string{`{"name":"Muse-01","op":"remove"}`, `{"name":"Muse-01","op":"remove","confirm":"Muse-02","revision":"0123456789abcdef"}`, `{"name":"Muse-01","op":"remove","confirm":"Muse-01","revision":"x"}`, `{"name":"Muse-00","op":"pause"}`, `{"name":"Muse-01","op":"pause","cmd":"test"}`, `{"name":"Muse-01","op":"pause"}{}`} {
		if serve(request{Method: "POST", Headers: headers, Body: []byte(body), Path: rootAPI + "change"}).StatusCode != 400 {
			t.Fatal("invalid request accepted")
		}
	}
	headers.Set("Sec-Fetch-Site", "cross-site")
	if serve(request{Method: "POST", Headers: headers, Path: rootAPI + "list"}).StatusCode != 403 {
		t.Fatal("bad origin")
	}
}
func TestWindowBoundary(t *testing.T) {
	h := http.Header{"X-Muse-Window": []string{strings.Repeat("a", 32)}}
	for _, op := range []string{"read", "write", "detach", "attach"} {
		r := serve(request{Method: "POST", Headers: h, Path: rootAPI + op, Body: []byte(`{"name":"Muse-01"}`)})
		if r.StatusCode != 410 && r.StatusCode != 428 {
			t.Fatal("missing session")
		}
	}
}
