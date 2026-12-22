// The optional gb-dev listener has its own route table. It never dispatches to
// the player or admin mux. Only the fenced Traefik service may reach this port.
package net

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/phreddrick/GB/go/internal/enrollmentapi"
)

const maxBrowserBundle = 900 * 1024

var browserAsset = regexp.MustCompile(`^assets/[A-Za-z0-9_-]+\.(js|css)$`)

// Configured labels are visible to admitted browser users before login.
var signInLabel = regexp.MustCompile("^[A-Za-z0-9]([A-Za-z0-9 '-]{0,30}[A-Za-z0-9])?$")

func parseSignInSpecies(raw string) ([]string, error) {
	const maxChoices = 16
	if raw == "" {
		return []string{}, nil
	}
	if len(raw) > maxChoices*32+maxChoices-1 {
		return nil, errors.New("dev browser sign-in choices exceed the size limit")
	}
	names := strings.Split(raw, ",")
	if len(names) > maxChoices {
		return nil, errors.New("too many dev browser sign-in choices")
	}
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		key := strings.ToLower(name)
		if !signInLabel.MatchString(name) || seen[key] {
			return nil, errors.New("invalid or duplicate dev browser sign-in label")
		}
		seen[key] = true
	}
	return names, nil
}

type DevBrowser struct {
	signInSpecies []string
	host          string
	clients       netip.Prefix
	files         map[string][]byte
}

// LoadDevBrowser validates the private policy and takes an immutable copy of the
// exact mounted release. A bad input prevents this instance from serving.
func LoadDevBrowser(host, cidr, bundleDir, digest, signInSpecies string) (*DevBrowser, error) {
	u, err := url.Parse("https://" + host)
	if err != nil || host == "" || u.Host != host || u.Hostname() == "" || strings.ContainsAny(host, "*%") {
		return nil, errors.New("invalid dev browser host")
	}
	clients, err := netip.ParsePrefix(cidr)
	if err != nil || clients != clients.Masked() || !privateClientRange(clients) {
		return nil, errors.New("expected a private dev browser client prefix outside the cluster pod and service networks")
	}
	names, err := parseSignInSpecies(signInSpecies)
	if err != nil {
		return nil, err
	}
	file, err := os.OpenInRoot(bundleDir, "browser.zip")
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, maxBrowserBundle+1))
	sum := sha256.Sum256(data)
	if err != nil || len(data) > maxBrowserBundle || hex.EncodeToString(sum[:]) != digest {
		return nil, errors.New("invalid dev browser bundle size or digest")
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	files := make(map[string][]byte)
	total := uint64(0)
	for _, entry := range z.File {
		path := "/" + entry.Name
		switch entry.Name {
		case "game/index.html", "game/home/index.html", "racegen/index.html":
			path = strings.TrimSuffix(path, "index.html")
		default:
			if !browserAsset.MatchString(entry.Name) {
				return nil, errors.New("unexpected browser asset path")
			}
		}
		if entry.Method != zip.Store || files[path] != nil || !entry.Mode().IsRegular() || entry.UncompressedSize64 == 0 || entry.UncompressedSize64 > maxBrowserBundle-total {
			return nil, errors.New("invalid browser asset")
		}
		total += entry.UncompressedSize64
		body, err := entry.Open()
		if err != nil {
			return nil, err
		}
		content, err := io.ReadAll(io.LimitReader(body, maxBrowserBundle+1))
		_ = body.Close()
		if err != nil || uint64(len(content)) != entry.UncompressedSize64 {
			return nil, errors.New("invalid browser asset length")
		}
		files[path] = content
	}
	for _, page := range []string{"/game/", "/game/home/", "/racegen/"} {
		if files[page] == nil {
			return nil, fmt.Errorf("missing browser page %s", page)
		}
	}
	return &DevBrowser{host: host, clients: clients, files: files, signInSpecies: names}, nil
}

func privateClientRange(p netip.Prefix) bool {
	// gb-dev RKE2 allocations from k8s-helpers/rke2/nodes.yaml.
	if p.Overlaps(netip.MustParsePrefix("10.42.0.0/16")) || p.Overlaps(netip.MustParsePrefix("10.43.0.0/16")) {
		return false
	}
	for _, block := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7"} {
		allowed := netip.MustParsePrefix(block)
		if allowed.Contains(p.Addr()) && p.Bits() >= allowed.Bits() {
			return true
		}
	}
	return false
}

// Traefik reports TLS WebSocket upgrades as wss. Only the console route
// accepts that scheme; its handler validates the handshake, Origin and ticket.
func secureBrowserForward(r *http.Request) bool {
	proto := r.Header.Values("X-Forwarded-Proto")
	if len(proto) != 1 {
		return false
	}
	return proto[0] == "https" || (proto[0] == "wss" && r.Method == http.MethodGet &&
		r.URL.RequestURI() == consolePath && websocket.IsWebSocketUpgrade(r))
}

// HTTP runs behind the dev-only websecure router. NetworkPolicy restricts
// which workloads can connect to this listener. The router checks the TCP peer
// and overwrites the forwarded scheme and client IP before forwarding.
func (b *DevBrowser) HTTP(srv *Server) *http.Server {
	// Domain separation keeps hosted read credentials unusable at /ws,
	// including on older binaries after a rollback using the same game secret.
	mux := http.NewServeMux()
	srv.registerBrowserGame(mux, "https://"+b.host, "gb/dev-browser/read-only/v1\x00"+b.host)
	mux.HandleFunc("GET /status", srv.handleStatus)
	mux.HandleFunc("GET /readyz", srv.HandleReadyz)
	mux.HandleFunc("GET /api/enroll/options", enrollmentapi.OptionsHandler)
	mux.HandleFunc("POST /api/enroll/cost", enrollmentapi.CostHandler)
	mux.HandleFunc("GET /api/local/sign-in-options", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, struct {
			Species []string `json:"species"`
		}{Species: b.signInSpecies})
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/racegen/", http.StatusFound) })
	for path, data := range b.files {
		pattern := path
		contentType := "text/html; charset=utf-8"
		if strings.HasSuffix(path, "/") {
			pattern += "{$}"
		} else if strings.HasSuffix(path, ".css") {
			contentType = "text/css"
		} else {
			contentType = "application/javascript"
		}
		mux.HandleFunc("GET "+pattern, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", contentType)
			_, _ = w.Write(data)
		})
	}
	slots := make(chan struct{}, 16)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		ip, err := netip.ParseAddr(r.Header.Get("X-Real-IP"))
		origins := r.Header.Values("Origin")
		if r.Host != b.host || !secureBrowserForward(r) ||
			err != nil || len(r.Header.Values("X-Real-IP")) != 1 || !b.clients.Contains(ip) ||
			len(origins) > 1 || (len(origins) == 1 && origins[0] != "https://"+b.host) ||
			(r.Method == http.MethodPost && len(origins) != 1) {
			http.Error(w, "private HTTPS client required", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		callback := srv.oidc != nil && r.Method == http.MethodGet && r.URL.Path == oidcCallback
		if r.URL.RawQuery != "" && !callback || r.URL.ForceQuery || r.URL.EscapedPath() != r.URL.Path || strings.Contains(r.URL.Path, "//") || strings.Contains(r.URL.Path, "/.") {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodPost {
			mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || mt != "application/json" {
				http.Error(w, "expected JSON", http.StatusUnsupportedMediaType)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, enrollmentapi.MaxBody)
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
			if r.Method == http.MethodPost && r.URL.Path == "/auth/oidc/start" {
				r = r.WithContext(context.WithValue(r.Context(), oidcClientKey{}, ip.Unmap()))
			}
			mux.ServeHTTP(w, r)
		default:
			http.Error(w, "client busy", http.StatusServiceUnavailable)
		}
	})
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
}
