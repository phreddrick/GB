// Command gb-local-client serves the browser clients and their loopback game adapter.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/gorilla/websocket"
	"github.com/phreddrick/GB/go/internal/browseraccount"
	"github.com/phreddrick/GB/go/internal/browserapi"
	"github.com/phreddrick/GB/go/internal/enrollmentapi"
	"github.com/phreddrick/GB/go/internal/model"
	gbnet "github.com/phreddrick/GB/go/internal/net"
)

func main() {
	port := flag.Int("port", 4173, "local browser port")
	gamePort := flag.Int("game-port", 8080, "local game player port")
	dist := flag.String("dist", "../typescript/dist", "built browser assets")
	var demoSpecies []string
	flag.Func("demo-species", "local sign-in choice (repeat for each enrolled display name)", func(name string) error {
		name = strings.TrimSpace(name)
		if name == "" || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return errors.New("expected a species display name")
		}
		for _, existing := range demoSpecies {
			if strings.EqualFold(existing, name) {
				return nil
			}
		}
		demoSpecies = append(demoSpecies, name)
		return nil
	})
	flag.Parse()
	if *port < 1 || *port > 65535 || *gamePort < 1 || *gamePort > 65535 || *port == *gamePort {
		log.Fatal("choose two distinct ports between 1 and 65535")
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(*port))
	server := http.Server{
		Addr: addr, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second,
		Handler: localHandler(addr, *gamePort, *dist, 3*time.Second, demoSpecies...),
	}
	log.Printf("Local browser client at http://%s", addr)
	log.Fatal(server.ListenAndServe())
}

func localHandler(addr string, gamePort int, dist string, timeout time.Duration, demoSpecies ...string) http.Handler {
	game := "http://127.0.0.1:" + strconv.Itoa(gamePort)
	mux := http.NewServeMux()
	// These labels come entirely from the local operator at startup.
	options := struct {
		Species []string `json:"species"`
	}{Species: append([]string{}, demoSpecies...)}
	mux.HandleFunc("/api/local/sign-in-options", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.RawQuery != "" {
			http.Error(w, "unexpected query", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(options)
	})
	mux.HandleFunc("/api/enroll/options", enrollmentapi.OptionsHandler)
	mux.HandleFunc("/api/enroll/cost", enrollmentapi.CostHandler)
	client := &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport:     &http.Transport{}, // Direct loopback connection, independent of proxy environment.
	}
	mux.Handle("GET /api/v1/me/console", consoleProxy(addr, game, timeout))
	// Fixed paths and methods only. Do not forward browser cookies, query
	// strings. Rebuild only the credentials and opt-ins used by each route.
	type gameRoute struct{ method, path string }
	routes := []gameRoute{
		{"GET", browseraccount.RegistrationPath}, {"POST", browseraccount.RegistrationPath + "/edit"}, {"POST", browseraccount.RequestPath}, {"GET", browseraccount.OptionsPath}, {"POST", browseraccount.LoginPath}, {"GET", browseraccount.SelfPath},
		{"GET", "/status"}, {"GET", "/readyz"}, {"POST", "/auth/login"}, {"GET", "/api/v1/me/home-system"},
		{"GET", "/api/v1/me/universe"}, {"GET", "/api/v1/me/race-profile"},
	}
	for _, path := range browserapi.ReadPatterns() {
		routes = append(routes, gameRoute{"GET", path})
	}
	for orbit := 1; orbit <= model.MaxPlanets; orbit++ {
		routes = append(routes, gameRoute{"GET", "/api/v1/me/home-system/planets/" + strconv.Itoa(orbit) + "/survey"})
	}
	for _, route := range routes {
		mux.HandleFunc(route.path, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != route.method {
				w.Header().Set("Allow", route.method)
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			if route.path == browserapi.Completion && (r.ContentLength != 0 || len(r.TransferEncoding) != 0) {
				http.Error(w, "unexpected completion input", http.StatusBadRequest)
				return
			}
			target := game
			if isRegistration(route.path) || route.path == browseraccount.RequestPath || isLogin(route.path) || route.path == browseraccount.OptionsPath || route.path == browseraccount.SelfPath || strings.HasPrefix(route.path, "/api/v1/me/") {
				target += "/api/browser"
			}
			if (route.path == browseraccount.RegistrationPath+"/edit" || route.path == browseraccount.RequestPath || route.path == browseraccount.LoginPath || isLogin(route.path) && r.Header.Get("X-GB-Console") == "1") && r.Header.Get("Origin") != "http://"+addr {
				http.Error(w, "same origin required", http.StatusForbidden)
				return
			}
			if !browserapi.ValidPath(r) {
				http.NotFound(w, r)
				return
			}
			serveGameJSON(w, r, client, route.method, target, r.URL.Path)
		})
	}
	files := http.FileServer(http.Dir(dist))
	mux.Handle("GET /assets/", files)
	for _, app := range []string{"game", "game/home", "racegen"} {
		mux.Handle("GET /"+app+"/{$}", files)
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/racegen/", http.StatusFound)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origins := r.Header.Values("Origin")
		if r.Host != addr || len(origins) > 1 || (len(origins) == 1 && origins[0] != "http://"+addr) {
			http.Error(w, "use the local client address", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		mux.ServeHTTP(w, r)
	})
}

func isRegistration(path string) bool {
	return path == browseraccount.RegistrationPath || path == browseraccount.RegistrationPath+"/edit"
}

func isLogin(path string) bool { return path == "/auth/login" || path == browseraccount.LoginPath }

const maxGameBody = 16 << 10

func serveGameJSON(w http.ResponseWriter, r *http.Request, client *http.Client, method, target, path string) {
	var payload io.Reader
	survey := strings.HasPrefix(path, "/api/v1/me/home-system/planets/")
	playerRead := strings.HasPrefix(path, "/api/v1/me/")
	private := isRegistration(path) || path == browseraccount.RequestPath || isLogin(path) || playerRead || path == browseraccount.SelfPath || path == browseraccount.OptionsPath
	if private && r.URL.RawQuery != "" {
		http.Error(w, "unexpected query", http.StatusBadRequest)
		return
	}
	if path == browseraccount.RegistrationPath+"/edit" || path == browseraccount.RequestPath || isLogin(path) {
		mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if mediaType != "application/json" {
			http.Error(w, "expected JSON", http.StatusUnsupportedMediaType)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
		if err != nil {
			http.Error(w, "invalid sign-in request", http.StatusBadRequest)
			return
		}
		payload = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(r.Context(), method, target, payload)
	if err != nil {
		http.Error(w, "invalid game address", http.StatusInternalServerError)
		return
	}
	// Only the validated route goes in Path. The request authority comes
	// exclusively from the adapter's fixed numeric-loopback target.
	req.URL.Path += path
	if path == browseraccount.RegistrationPath+"/edit" || path == browseraccount.RequestPath || isLogin(path) {
		req.Header.Set("Content-Type", "application/json")
		if isRegistration(path) || path == browseraccount.LoginPath || path == browseraccount.RequestPath {
			req.Header.Set("Origin", "http://"+req.URL.Host)
		}
		if isLogin(path) && r.Header.Get("X-GB-Console") == "1" {
			req.Header.Set("X-GB-Console", "1")
			req.Header.Set("Origin", "http://"+req.URL.Host)
		}
	}
	if playerRead || isRegistration(path) || path == browseraccount.SelfPath {
		if len(r.Header.Values("Authorization")) > 1 {
			http.Error(w, "sign in required", http.StatusUnauthorized)
			return
		}
		req.Header.Set("Authorization", r.Header.Get("Authorization"))
		if path == browserapi.Chart || r.Pattern == browserapi.System || strings.HasSuffix(path, "/surface") {
			for _, header := range []string{browserapi.MapShipsHeader, browserapi.ShipDetailsHeader} {
				if r.Header.Get(header) == "1" {
					req.Header.Set(header, "1")
				}
			}
		}
		if strings.HasSuffix(path, "/surface") && r.Header.Get(browserapi.SectorCiviliansHeader) == "1" {
			req.Header.Set(browserapi.SectorCiviliansHeader, "1")
		}
		if path == browserapi.Chart || r.Pattern == browserapi.System {
			for _, header := range []string{browserapi.MapOrdersHeader, browserapi.ProbeOrdersHeader, browserapi.ProbeFuelHeader} {
				if r.Header.Get(header) == "1" {
					req.Header.Set(header, "1")
				}
			}
		}
		if r.Pattern == browserapi.System && r.Header.Get(browserapi.SystemHazardsHeader) == "1" {
			req.Header.Set(browserapi.SystemHazardsHeader, "1")
		}
		if r.Pattern == browserapi.System && r.Header.Get(browserapi.OrbitNamesHeader) == "1" {
			req.Header.Set(browserapi.OrbitNamesHeader, "1")
		}
		if r.Pattern == browserapi.System && r.Header.Get(browserapi.StarOrbitHeader) == "1" {
			req.Header.Set(browserapi.StarOrbitHeader, "1")
		}
		if path == browserapi.Chart {
			for _, header := range []string{browserapi.ShipRoutesHeader, browserapi.SettlementsHeader} {
				if r.Header.Get(header) == "1" {
					req.Header.Set(header, "1")
				}
			}
		}
		if path == browserapi.Chart && r.Header.Get(browserapi.UnexploredHeader) == "1" {
			req.Header.Set(browserapi.UnexploredHeader, "1")
			if r.Header.Get(browserapi.StarNamesHeader) == "1" {
				req.Header.Set(browserapi.StarNamesHeader, "1")
			}
		}
		if (r.Pattern == browserapi.System || path == "/api/v1/me/home-system") && r.Header.Get(browserapi.OrbitTypesHeader) == "1" {
			req.Header.Set(browserapi.OrbitTypesHeader, "1")
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, "game server unavailable", http.StatusBadGateway)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if private && (isRegistration(path) && (resp.StatusCode == 409 || resp.StatusCode == 404) || resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusServiceUnavailable || (resp.StatusCode == http.StatusNotFound && (playerRead || path == browseraccount.RequestPath || path == browseraccount.OptionsPath || path == browseraccount.LoginPath || path == browseraccount.SelfPath))) {
		http.Error(w, http.StatusText(resp.StatusCode), resp.StatusCode)
		return
	}
	if resp.StatusCode != http.StatusOK && (path != "/readyz" || resp.StatusCode != http.StatusServiceUnavailable) {
		http.Error(w, "unexpected game server response", http.StatusBadGateway)
		return
	}
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	limit := maxGameBody
	if strings.HasSuffix(path, "/surface") {
		limit = 8 << 20 // full terrain plus the visible landed fleet
	} else if survey {
		limit = 64 << 10 // at most one projected sector per surface cell
	} else if path == browserapi.Completion {
		limit = 64 << 10 // bounded collection of display tokens
	} else if req.Header.Get(browserapi.MapShipsHeader) == "1" {
		limit = 4 << 20 // authorized fleet identities, like the Home fleet
	} else if path == "/api/v1/me/universe" || path == browserapi.Chart {
		limit = 64 << 10 // bounded star chart
	} else if path == "/api/v1/me/home-system" {
		limit = 4 << 20 // fleet lists can exceed the status payload budget
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	object := bytes.TrimSpace(body)
	if err != nil || len(body) > limit || mediaType != "application/json" || len(object) == 0 || object[0] != '{' || !json.Valid(object) {
		http.Error(w, "invalid game server response", http.StatusBadGateway)
		return
	}
	if status := resp.Header.Get("X-GB-Console-Status"); isLogin(path) && (status == "busy" || status == "ineligible") {
		w.Header().Set("X-GB-Console-Status", status)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(body)
}

// Tunnel only this WebSocket upgrade to the fixed numeric loopback backend.
// Rebuild the handshake without forwarding cookies or Authorization headers.
func consoleProxy(addr, game string, timeout time.Duration) http.Handler {
	const path = "/api/v1/me/console"
	target, _ := url.Parse(game)
	proxy := &httputil.ReverseProxy{
		Transport: &http.Transport{ResponseHeaderTimeout: timeout},
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL = &url.URL{Scheme: target.Scheme, Host: target.Host, Path: "/api/browser" + path}
			p.Out.Host = target.Host
			p.Out.Header = make(http.Header)
			p.Out.Header.Set("Origin", game)
			p.Out.Header.Set("Upgrade", "websocket")
			p.Out.Header.Set("Connection", "Upgrade")
			p.Out.Header.Set("Sec-WebSocket-Key", p.In.Header.Get("Sec-WebSocket-Key"))
			p.Out.Header.Set("Sec-WebSocket-Version", p.In.Header.Get("Sec-WebSocket-Version"))
			if slices.Contains(websocket.Subprotocols(p.In), gbnet.ScopeStatusProtocol) {
				p.Out.Header.Set("Sec-WebSocket-Protocol", gbnet.ScopeStatusProtocol)
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			if resp.StatusCode != http.StatusSwitchingProtocols {
				return errors.New("console unavailable")
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "console unavailable", http.StatusBadGateway)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.RequestURI() != path || r.Header.Get("Origin") != "http://"+addr ||
			!strings.EqualFold(r.Header.Get("Upgrade"), "websocket") || r.Header.Get("Sec-WebSocket-Version") != "13" {
			http.Error(w, "same-origin WebSocket required", http.StatusForbidden)
			return
		}
		proxy.ServeHTTP(w, r)
	})
}
