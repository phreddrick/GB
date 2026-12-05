// Command gb-local-client serves the browser clients and their local read-only APIs.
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
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/phreddrick/GB/go/internal/enrollmentapi"
	"github.com/phreddrick/GB/go/internal/model"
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
	// Fixed paths and methods only. Do not forward browser cookies, query
	// strings or headers other than the home view's bearer credential.
	type gameRoute struct{ method, path string }
	routes := []gameRoute{
		{"GET", "/status"}, {"GET", "/readyz"}, {"POST", "/auth/login"}, {"GET", "/api/v1/me/home-system"},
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
			serveGameJSON(w, r, client, route.method, game+route.path, route.path)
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

const maxGameBody = 16 << 10

func serveGameJSON(w http.ResponseWriter, r *http.Request, client *http.Client, method, target, path string) {
	var payload io.Reader
	survey := strings.HasPrefix(path, "/api/v1/me/home-system/planets/")
	playerRead := path == "/api/v1/me/home-system" || survey
	private := path == "/auth/login" || playerRead
	if private && r.URL.RawQuery != "" {
		http.Error(w, "unexpected query", http.StatusBadRequest)
		return
	}
	if path == "/auth/login" {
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
	if path == "/auth/login" {
		req.Header.Set("Content-Type", "application/json")
	}
	if playerRead {
		if len(r.Header.Values("Authorization")) > 1 {
			http.Error(w, "sign in required", http.StatusUnauthorized)
			return
		}
		req.Header.Set("Authorization", r.Header.Get("Authorization"))
	}
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, "game server unavailable", http.StatusBadGateway)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if private && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusServiceUnavailable || (survey && resp.StatusCode == http.StatusNotFound)) {
		http.Error(w, http.StatusText(resp.StatusCode), resp.StatusCode)
		return
	}
	if resp.StatusCode != http.StatusOK && (path != "/readyz" || resp.StatusCode != http.StatusServiceUnavailable) {
		http.Error(w, "unexpected game server response", http.StatusBadGateway)
		return
	}
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	limit := maxGameBody
	if survey {
		limit = 64 << 10 // at most one projected sector per surface cell
	} else if playerRead {
		limit = 4 << 20 // fleet lists can exceed the status payload budget
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	object := bytes.TrimSpace(body)
	if err != nil || len(body) > limit || mediaType != "application/json" || len(object) == 0 || object[0] != '{' || !json.Valid(object) {
		http.Error(w, "invalid game server response", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(body)
}
