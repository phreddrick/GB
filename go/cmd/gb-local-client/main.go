// Command gb-local-client serves the browser clients and their local read-only APIs.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/phreddrick/GB/go/internal/enrollmentapi"
)

func main() {
	port := flag.Int("port", 4173, "local browser port")
	gamePort := flag.Int("game-port", 8080, "local game player port")
	dist := flag.String("dist", "../typescript/dist", "built browser assets")
	flag.Parse()
	if *port < 1 || *port > 65535 || *gamePort < 1 || *gamePort > 65535 || *port == *gamePort {
		log.Fatal("choose two distinct ports between 1 and 65535")
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(*port))
	server := http.Server{
		Addr: addr, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second,
		Handler: localHandler(addr, *gamePort, *dist, 3*time.Second),
	}
	log.Printf("Local browser client at http://%s", addr)
	log.Fatal(server.ListenAndServe())
}

func localHandler(addr string, gamePort int, dist string, timeout time.Duration) http.Handler {
	game := "http://127.0.0.1:" + strconv.Itoa(gamePort)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/enroll/options", enrollmentapi.OptionsHandler)
	mux.HandleFunc("/api/enroll/cost", enrollmentapi.CostHandler)
	client := &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport:     &http.Transport{}, // Direct loopback connection, independent of proxy environment.
	}
	for _, path := range []string{"/status", "/readyz"} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				w.Header().Set("Allow", http.MethodGet)
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			serveGameJSON(w, r, client, game+path, path == "/readyz")
		})
	}
	files := http.FileServer(http.Dir(dist))
	mux.Handle("GET /assets/", files)
	for _, app := range []string{"game", "racegen"} {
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

func serveGameJSON(w http.ResponseWriter, r *http.Request, client *http.Client, target string, readiness bool) {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target, nil)
	if err != nil {
		http.Error(w, "invalid game address", http.StatusInternalServerError)
		return
	}
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, "game server unavailable", http.StatusBadGateway)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK && (!readiness || resp.StatusCode != http.StatusServiceUnavailable) {
		http.Error(w, "unexpected game server response", http.StatusBadGateway)
		return
	}
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxGameBody+1))
	object := bytes.TrimSpace(body)
	if err != nil || len(body) > maxGameBody || mediaType != "application/json" || len(object) == 0 || object[0] != '{' || !json.Valid(object) {
		http.Error(w, "invalid game server response", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(body)
}
