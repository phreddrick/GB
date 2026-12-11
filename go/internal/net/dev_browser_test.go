package net

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDevBrowserBundle(t *testing.T) {
	dir := t.TempDir()
	var data bytes.Buffer
	z := zip.NewWriter(&data)
	for _, path := range []string{"game/index.html", "game/home/index.html", "racegen/index.html", "assets/main.js"} {
		f, err := z.CreateHeader(&zip.FileHeader{Name: path, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte("fixture")); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "browser.zip"), data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	sum := fmt.Sprintf("%x", sha256.Sum256(data.Bytes()))
	for _, tc := range []struct {
		host, cidr, sum string
		valid           bool
	}{
		{"demo.test", "192.168.4.12/32", sum, true}, {"demo.test", "192.168.4.12/32", "", false},
		{"demo.test", "0.0.0.0/0", sum, false}, {"demo.test", "192.168.0.0/13", sum, false},
		{"demo.test", "", sum, false}, {"demo.test", "203.0.113.7/32", sum, false},
		{"*.test", "10.0.0.1/32", sum, false}, {"demo.test/else", "10.0.0.1/32", sum, false},
	} {
		_, err := LoadDevBrowser(tc.host, tc.cidr, dir, tc.sum, "")
		if (err == nil) != tc.valid {
			t.Errorf("host=%q cidr=%q valid=%v: %v", tc.host, tc.cidr, tc.valid, err)
		}
	}
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{"", `{"species":[]}`},
		{"Vesper,Ember Scouts", `{"species":["Vesper","Ember Scouts"]}`},
	} {
		b, err := LoadDevBrowser("demo.test", "10.1.2.3/32", dir, sum, tc.raw)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("GET", "https://demo.test/api/local/sign-in-options", nil)
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("X-Real-IP", "10.1.2.3")
		rec := httptest.NewRecorder()
		// No game or identity store is needed to serve the configured labels.
		b.HTTP(&Server{cfg: testCfg(t, nil)}).Handler.ServeHTTP(rec, r)
		if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" || strings.TrimSpace(rec.Body.String()) != tc.want {
			t.Fatalf("unexpected sign-in options: status %d, body %q", rec.Code, rec.Body)
		}
	}
	maxNames := make([]string, 16)
	for i := range maxNames {
		maxNames[i] = fmt.Sprintf("%032d", i)
	}
	if _, err := LoadDevBrowser("demo.test", "10.1.2.3/32", dir, sum, strings.Join(maxNames, ",")); err != nil {
		t.Fatalf("maximum valid labels: %v", err)
	}
	for _, raw := range []string{"Vesper,", ",Vesper", "Vesper,vesper", " Vesper", "Vesper\n", "A$(ENV)",
		strings.Repeat("A", 33), "A,B,C,D,E,F,G,H,I,J,K,L,M,N,O,P,Q", strings.Repeat("a", 528)} {
		if _, err := LoadDevBrowser("demo.test", "10.1.2.3/32", dir, sum, raw); err == nil {
			t.Error("accepted invalid sign-in choices")
		}
	}
	// Check through the startup loader, including its canonical network-address check.
	for _, tc := range []struct {
		cidr    string
		allowed bool
	}{
		{"10.0.0.0/8", false}, {"10.42.0.0/15", false},
		{"10.42.0.0/16", false}, {"10.43.0.0/16", false},
		{"10.42.1.0/24", false}, {"10.43.0.10/32", false},
		{"10.42.255.255/32", false}, {"10.43.255.255/32", false},
		{"10.41.255.255/32", true}, {"10.44.0.0/24", true},
		{"10.41.255.255/24", false}, {"10.99.0.7/32", true}, {"fd23::/64", true},
	} {
		_, err := LoadDevBrowser("demo.test", tc.cidr, dir, sum, "")
		if (err == nil) != tc.allowed {
			t.Errorf("client prefix %s: allowed=%v, got %v", tc.cidr, tc.allowed, err)
		}
	}
}

func TestDevBrowserBoundary(t *testing.T) {
	srv := New(testCfg(t, map[string]string{"GB_ADDR": "0.0.0.0:8080"}), newFakeEngine(), Options{})
	b := DevBrowser{host: "demo.test", clients: netip.MustParsePrefix("10.1.2.3/32"), files: map[string][]byte{"/game/": []byte("game")}}
	handler := b.HTTP(srv).Handler
	req := func(method, path, body string) *http.Request {
		r := httptest.NewRequest(method, "https://demo.test"+path, strings.NewReader(body))
		r.Header.Set("X-Real-IP", "10.1.2.3")
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("Origin", "https://demo.test")
		r.Header.Set("Content-Type", "application/json")
		return r
	}
	serve := func(r *http.Request, code int) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		if rec.Code != code || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %s returned %d, want %d with no-store", r.Method, r.URL.Path, rec.Code, code)
		}
		return rec
	}
	for _, path := range []string{"/ws", "/admin/v1/status", "/metrics", "/api/enroll", "/enroll", "/livez", "/api/v1/players/1", "/game/extra", "/assets/", "/game/?token=anything", "/game/%2e%2e/ws"} {
		serve(req("GET", path, ""), 404)
	}
	serve(req("GET", "/game/", ""), 200)
	t.Run("forwarded console protocol", func(t *testing.T) {
		for _, tc := range []struct {
			name, method, path, connection, upgrade string
			protos                                  []string
			want                                    int
		}{
			// Leave out Sec-WebSocket-Version. Only the real upgrader returns
			// 400 here, so these two controls distinguish it from the 403 fence.
			{"secure websocket", "GET", consolePath, "keep-alive, Upgrade", "websocket", []string{"wss"}, 400},
			{"https websocket", "GET", consolePath, "Upgrade", "websocket", []string{"https"}, 400},
			{"cleartext websocket", "GET", consolePath, "Upgrade", "websocket", []string{"ws"}, 403},
			{"cleartext http", "GET", consolePath, "Upgrade", "websocket", []string{"http"}, 403},
			{"missing proto", "GET", consolePath, "Upgrade", "websocket", nil, 403},
			{"duplicate proto", "GET", consolePath, "Upgrade", "websocket", []string{"wss", "wss"}, 403},
			{"joined proto", "GET", consolePath, "Upgrade", "websocket", []string{"wss, https"}, 403},
			{"other route", "GET", "/game/", "Upgrade", "websocket", []string{"wss"}, 403},
			{"query", "GET", consolePath + "?x=1", "Upgrade", "websocket", []string{"wss"}, 403},
			{"wrong method", "POST", consolePath, "Upgrade", "websocket", []string{"wss"}, 403},
			{"missing connection upgrade", "GET", consolePath, "keep-alive", "websocket", []string{"wss"}, 403},
			{"other upgrade", "GET", consolePath, "Upgrade", "other", []string{"wss"}, 403},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r := req(tc.method, tc.path, "")
				r.Header["X-Forwarded-Proto"] = tc.protos
				r.Header.Set("Connection", tc.connection)
				r.Header.Set("Upgrade", tc.upgrade)
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, r)
				if rec.Code != tc.want {
					t.Fatalf("status %d, want %d: %s", rec.Code, tc.want, rec.Body)
				}
			})
		}
	})
	serve(req("POST", "/api/local/sign-in-options", "{}"), 405)
	serve(req("GET", "/api/v1/me/home-system", ""), 401)
	for _, path := range []string{universePath, profilePath} {
		serve(req("GET", path, ""), 401)
		serve(req("POST", path, "{}"), 405)
		serve(req("GET", path+"/2", ""), 404)
		serve(req("GET", path+"?player=2", ""), 404)
		r := req("GET", path, "")
		r.Header.Set("Origin", "https://elsewhere.test")
		serve(r, 403)
		r = req("GET", path, "")
		r.Header.Set("X-Real-IP", "10.1.2.4")
		serve(r, 403)
	}
	for _, path := range []string{"/api/v1/me/systems", "/api/v1/me/systems/0", "/api/v1/me/systems/0/planets/1/surface", "/api/v1/me/home-system/planets/1/surface", "/api/v1/me/help", "/api/v1/me/help/cs", "/api/v1/me/help/ship-types", "/api/v1/me/completion"} {
		serve(req("GET", path, ""), 401)
		serve(req("POST", path, "{}"), 405)
		r := req("GET", path, "")
		r.Header.Set("Origin", "https://elsewhere.test")
		serve(r, 403)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req("GET", path, ""))
		if rec.Code != 404 {
			t.Errorf("standard listener exposed %s", path)
		}
	}
	serve(req("POST", "/api/v1/me/home-system", "{}"), 405)
	serve(req("POST", "/api/enroll", "{}"), 404)
	for _, change := range []func(*http.Request){
		func(r *http.Request) { r.Host = "elsewhere.test" },
		func(r *http.Request) { r.Header.Set("Origin", "https://elsewhere.test") },
		func(r *http.Request) { r.Header.Add("Origin", "https://demo.test") },
		func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "http") },
		func(r *http.Request) { r.Header.Del("X-Real-IP"); r.Header.Set("X-Forwarded-For", "10.1.2.3") },
		func(r *http.Request) { r.Header.Set("X-Real-IP", "10.1.2.4") },
		func(r *http.Request) { r.Header.Add("X-Real-IP", "10.1.2.4") },
	} {
		for _, path := range []string{"/game/", "/api/local/sign-in-options"} {
			r := req("GET", path, "")
			change(r)
			serve(r, 403)
		}
	}
	login := req("POST", "/auth/login", `{"race":"Testers","governor":0,"password":"pw"}`)
	var session struct{ Token string }
	if err := json.Unmarshal(serve(login, 200).Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	ws := req("GET", "/ws", "")
	ws.Header.Set("Authorization", "Bearer "+session.Token)
	resp := httptest.NewRecorder()
	srv.Handler().ServeHTTP(resp, ws)
	if resp.Code != 401 || !strings.Contains(resp.Body.String(), "invalid token") {
		t.Fatal("hosted credential passed gameplay verification")
	}
	r := req("GET", "/api/v1/me/home-system", "")
	r.Header.Set("Authorization", "Bearer "+session.Token)
	serve(r, 503) // Valid read credential reaches the unavailable fixture actor.
	r = req("GET", "/api/v1/me/completion", "not a draft input")
	r.Header.Set("Authorization", "Bearer "+session.Token)
	serve(r, 400)
	serve(req("GET", "/api/v1/me/completion?draft=not-supported", ""), 404)
	login.Header.Del("Origin")
	serve(login, 403)
	for _, path := range []string{"/api/v1/me/home-system", "/api/v1/me/home-system/planets/1/survey", universePath, profilePath, "/game/", "/api/enroll/options", "/api/local/sign-in-options"} {
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req("GET", path, ""))
		if rec.Code != 404 {
			t.Errorf("standard player listener exposes %s", path)
		}
	}
}
