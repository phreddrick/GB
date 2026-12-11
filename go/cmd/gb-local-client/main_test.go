package main

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

const browserAddr = "127.0.0.1:4173"

func callLocal(h http.Handler, method, path, host string, origins ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	r.Host = host
	for _, origin := range origins {
		r.Header.Add("Origin", origin)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestLocalRoutes(t *testing.T) {
	h := localHandler(browserAddr, 1, t.TempDir(), time.Second)
	for _, tc := range []struct {
		name, method, path, host string
		origins                  []string
		want                     int
	}{
		{"direct navigation", "GET", "/", browserAddr, nil, 302},
		{"read options", "GET", "/api/enroll/options", browserAddr, nil, 200},
		{"same origin", "GET", "/api/enroll/options", browserAddr, []string{"http://" + browserAddr}, 200},
		{"other host", "GET", "/api/enroll/options", "other.invalid", nil, 403},
		{"other origin", "GET", "/api/enroll/options", browserAddr, []string{"http://localhost:4173"}, 403},
		{"multiple origins", "GET", "/api/enroll/options", browserAddr, []string{"http://" + browserAddr, "null"}, 403},
		{"foreign cost", "POST", "/api/enroll/cost", browserAddr, []string{"null"}, 403},
		{"cost rejects empty spec", "POST", "/api/enroll/cost", browserAddr, nil, 400},
		{"options method", "POST", "/api/enroll/options", browserAddr, nil, 405},
		{"cost method", "GET", "/api/enroll/cost", browserAddr, nil, 405},
		{"status method", "POST", "/status", browserAddr, nil, 405},
		{"ready method", "HEAD", "/readyz", browserAddr, nil, 405},
		{"no signup", "POST", "/api/enroll", browserAddr, nil, 404},
		{"no admin routes", "GET", "/admin/v1/status", browserAddr, nil, 404},
		{"no other game routes", "GET", "/livez", browserAddr, nil, 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := callLocal(h, tc.method, tc.path, tc.host, tc.origins...).Code; got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
}

func TestGameReads(t *testing.T) {
	const body = `{"mode":"SERVING"}`
	for _, tc := range []struct {
		name, path, media, body string
		upstream, want          int
	}{
		{"status", "/status", "application/json", body, 200, 200},
		{"ready", "/readyz", "application/json; charset=utf-8", `{"ok":true}`, 200, 200},
		{"not ready", "/readyz", "application/json", `{"ok":false}`, 503, 503},
		{"status unavailable", "/status", "application/json", body, 503, 502},
		{"ready failure", "/readyz", "application/json", body, 500, 502},
		{"redirect", "/status", "application/json", body, 302, 502},
		{"wrong content type", "/status", "text/html", body, 200, 502},
		{"invalid JSON", "/status", "application/json", "{", 200, 502},
		{"not an object", "/readyz", "application/json", "null", 503, 502},
		{"oversize", "/status", "application/json", body + strings.Repeat(" ", maxGameBody), 200, 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Method != "GET" || r.URL.RequestURI() != tc.path || r.Header.Get("Cookie") != "" {
					t.Errorf("unexpected forwarded request %s %s", r.Method, r.URL.RequestURI())
				}
				w.Header().Set("Content-Type", tc.media)
				if tc.upstream == 302 {
					w.Header().Set("Location", "/elsewhere")
				}
				w.WriteHeader(tc.upstream)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			port := server.Listener.Addr().(*net.TCPAddr).Port
			h := localHandler(browserAddr, port, t.TempDir(), time.Second)
			r := httptest.NewRequest("GET", tc.path+"?port=1", nil)
			r.Host = browserAddr
			r.Header.Set("Cookie", "theme=dark")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.want || requests.Load() != 1 {
				t.Fatalf("got HTTP %d and %d upstream requests", w.Code, requests.Load())
			}
			if tc.want != 502 && (w.Body.String() != tc.body || w.Header().Get("Content-Type") != "application/json") {
				t.Fatal("expected unchanged JSON response")
			}
		})
	}
}

func TestUnavailableGame(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	h := localHandler(browserAddr, server.Listener.Addr().(*net.TCPAddr).Port, t.TempDir(), 100*time.Millisecond)
	if got := callLocal(h, "GET", "/readyz", browserAddr).Code; got != 502 {
		t.Fatalf("body timeout returned %d", got)
	}
	server.Close()
	if got := callLocal(h, "GET", "/status", browserAddr).Code; got != 502 {
		t.Fatalf("connection failure returned %d", got)
	}
}

func TestPrivateRoutes(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{"POST", "/api/v1/me/home-system", 405},
		{"POST", "/api/v1/me/universe", 405},
		{"GET", "/api/v1/me/universe?player=2", 400},
		{"GET", "/api/v1/me/race-profile?player=2", 400},
		{"GET", "/api/v1/me/race-profile/2", 404},
		{"GET", "/api/v1/me/home-system?player=2", 400},
		{"GET", "/api/v1/players/2/home-system", 404},
		{"GET", "/api/v1/me/home-system/1", 404},
		{"GET", "/auth/login", 405},
		{"POST", "/api/v1/me/home-system/planets/1/survey", 405},
		{"GET", "/api/v1/me/home-system/planets/1/survey?player=2", 400},
		{"GET", "/api/v1/me/home-system/planets/0/survey", 404},
		{"GET", "/api/v1/me/home-system/planets/11/survey", 404},
		{"GET", "/api/v1/me/home-system/planets/01/survey", 404},
		{"GET", "/api/v1/stars/2/planets/1/survey", 404},
		{"GET", "/api/v1/me/systems/256", 404},
		{"GET", "/api/v1/me/systems/01", 404},
		{"GET", "/api/v1/me/systems/0/planets/0/surface", 404},
		{"GET", "/api/v1/me/systems/0/planets/11/surface", 404},
		{"GET", "/api/v1/me/help/cs?player=2", 400},
		{"GET", "/api/v1/me/help/UPPER", 404},
		{"GET", "/api/v1/me/completion?draft=not-supported", 400},
		{"POST", "/api/v1/me/completion", 405},
		{"POST", "/api/v1/me/systems/0", 405},
		{"POST", "/auth/login?governor=1", 400},
		{"POST", "/auth/login", 415},
	} {
		h := localHandler(browserAddr, 1, t.TempDir(), time.Second)
		if got := callLocal(h, tc.method, tc.path, browserAddr).Code; got != tc.want {
			t.Errorf("%s %s: %d", tc.method, tc.path, got)
		}
	}
	h := localHandler(browserAddr, 1, t.TempDir(), time.Second)
	if got := callLocal(h, "GET", "/api/v1/me/home-system", browserAddr, "http://elsewhere.invalid").Code; got != 403 {
		t.Fatal(got)
	}
	r := httptest.NewRequest("POST", "/auth/login", strings.NewReader(strings.Repeat("x", 4097)))
	r.Header.Set("Content-Type", "application/json")
	r.Host = browserAddr
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 400 {
		t.Fatal("oversized sign-in body", w.Code)
	}
}

func TestLocalSignInOptions(t *testing.T) {
	const path = "/api/local/sign-in-options"
	// The configured game port has no listener. Suggestions are static adapter data.
	configured := localHandler(browserAddr, 1, t.TempDir(), time.Second, "Antares", "Vesper")
	for _, tc := range []struct {
		h    http.Handler
		body string
	}{
		{configured, `{"species":["Antares","Vesper"]}`},
		{localHandler(browserAddr, 1, t.TempDir(), time.Second), `{"species":[]}`},
	} {
		w := callLocal(tc.h, "GET", path, browserAddr, "http://"+browserAddr)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || strings.TrimSpace(w.Body.String()) != tc.body {
			t.Fatalf("unexpected local options: %d %s", w.Code, w.Body.String())
		}
	}
	for _, tc := range []struct {
		method, path, host string
		origins            []string
		want               int
	}{
		{"GET", path, "elsewhere.invalid", nil, 403},
		{"GET", path, browserAddr, []string{"http://elsewhere.invalid"}, 403},
		{"POST", path, browserAddr, nil, 405},
		{"HEAD", path, browserAddr, nil, 405},
		{"GET", path + "?race=Antares", browserAddr, nil, 400},
	} {
		w := callLocal(configured, tc.method, tc.path, tc.host, tc.origins...)
		if w.Code != tc.want || strings.Contains(w.Body.String(), "Antares") {
			t.Fatal("unexpected options refusal", w.Code)
		}
	}
}

func TestLocalTicketLoginOriginAndHost(t *testing.T) {
	var calls atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "POST" || r.URL.Path != "/api/browser/auth/login" || r.Header.Get("Origin") != "http://"+r.Host || r.Header.Get("X-GB-Console") != "1" {
			t.Error("unexpected backend sign-in")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-GB-Console-Status", "busy")
		_, _ = io.WriteString(w, `{"token":"fixture"}`)
	}))
	defer backend.Close()
	h := localHandler(browserAddr, backend.Listener.Addr().(*net.TCPAddr).Port, t.TempDir(), time.Second)
	for _, tc := range []struct {
		name, host string
		origins    []string
		want       int
	}{
		{"missing origin", browserAddr, nil, 403}, {"different origin", browserAddr, []string{"http://other.test"}, 403},
		{"repeated origin", browserAddr, []string{"http://" + browserAddr, "http://" + browserAddr}, 403},
		{"hostname alias", "localhost:4173", []string{"http://" + browserAddr}, 403},
		{"numeric origin and host", browserAddr, []string{"http://" + browserAddr}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/auth/login", strings.NewReader(`{"race":"Fixture","password":"fixture","governor":0}`))
			r.Host = tc.host
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-GB-Console", "1")
			for _, o := range tc.origins {
				r.Header.Add("Origin", o)
			}
			before := calls.Load()
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("got HTTP %d", w.Code)
			}
			if tc.want == 200 {
				if calls.Load() != before+1 || w.Header().Get("X-GB-Console-Status") != "busy" {
					t.Fatal("lost backend busy status")
				}
			} else if calls.Load() != before {
				t.Fatal("refused login reached backend")
			}
		})
	}
}

func TestConsoleProxyHandshakeGuards(t *testing.T) {
	var calls atomic.Int32
	upgrader := websocket.Upgrader{}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/api/browser/api/v1/me/console" {
			t.Error("unexpected console path")
		}
		c, err := upgrader.Upgrade(w, r, nil)
		if err == nil {
			_ = c.Close()
		}
	}))
	defer backend.Close()
	proxy := consoleProxy(browserAddr, backend.URL, time.Second)
	const path = "/api/v1/me/console"
	for _, tc := range []struct{ field, value string }{{"Origin", ""}, {"Origin", "http://other.test"}, {"Upgrade", ""}, {"Upgrade", "other"}, {"Sec-WebSocket-Version", "12"}} {
		t.Run(tc.field+"/"+tc.value, func(t *testing.T) {
			r := httptest.NewRequest("GET", path, nil)
			r.Header.Set("Origin", "http://"+browserAddr)
			r.Header.Set("Connection", "Upgrade")
			r.Header.Set("Upgrade", "websocket")
			r.Header.Set("Sec-WebSocket-Version", "13")
			r.Header.Set(tc.field, tc.value)
			w := httptest.NewRecorder()
			proxy.ServeHTTP(w, r)
			if w.Code != 403 || calls.Load() != 0 {
				t.Fatal("request was not rejected by the proxy guard")
			}
		})
	}
	front := httptest.NewServer(proxy)
	defer front.Close()
	c, r, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(front.URL, "http")+path, http.Header{"Origin": {"http://" + browserAddr}})
	if r != nil {
		_ = r.Body.Close()
	}
	if err != nil {
		t.Fatal("valid handshake refused", err)
	}
	_ = c.Close()
	if calls.Load() != 1 {
		t.Fatal("valid handshake did not reach backend exactly once")
	}
}
