package net

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/phreddrick/GB/go/internal/browserapi"
)

const consolePath = "/api/v1/me/console"

// Each listener has a separate pool. A ticket can be redeemed only once, on
// the same browser listener, immediately after password authentication.
type consoleTicket struct {
	identity Identity
	deadline time.Time
}

type consoleTickets struct {
	mu      sync.Mutex
	pending map[string]consoleTicket
}

func (t *consoleTickets) issue(id Identity, now time.Time) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	for key, entry := range t.pending {
		if !now.Before(entry.deadline) {
			delete(t.pending, key)
		}
	}
	if id.God || len(t.pending) >= 128 {
		return ""
	}
	key := rand.Text()
	t.pending[key] = consoleTicket{id, now.Add(30 * time.Second)}
	return key
}

func (t *consoleTickets) consume(key string, now time.Time) (Identity, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	entry, found := t.pending[key]
	delete(t.pending, key)
	return entry.identity, found && now.Before(entry.deadline) && now.Unix() < entry.identity.ExpiresAt && !entry.identity.God
}

// registerBrowserGame is shared by the fenced HTTPS listener and the
// numeric-loopback adapter backend. Neither mounts the player or admin mux.
func (srv *Server) registerBrowserGame(mux *http.ServeMux, origin, readDomain string) {
	mac := hmac.New(sha256.New, []byte(srv.cfg.JWTSecret))
	_, _ = io.WriteString(mac, readDomain)
	key := mac.Sum(nil)
	tickets := &consoleTickets{pending: make(map[string]consoleTicket)}
	srv.registerAccounts(mux, origin, key, tickets)
	mux.HandleFunc("POST /auth/login", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-GB-Console") == "1" {
			if origins := r.Header.Values("Origin"); len(origins) != 1 || origins[0] != origin {
				http.Error(w, "same origin required", http.StatusForbidden)
				return
			}
			srv.login(w, r, key, tickets)
			return
		}
		srv.login(w, r, key, nil)
	})
	read := func(w http.ResponseWriter, r *http.Request) { srv.playerViewRead(w, r, key) }
	mux.HandleFunc("GET /api/v1/me/home-system", read)
	mux.HandleFunc("GET "+universePath, read)
	mux.HandleFunc("GET "+profilePath, read)
	mux.HandleFunc("GET "+surveyPattern, read)
	for _, p := range browserapi.ReadPatterns() {
		mux.HandleFunc("GET "+p, read)
	}

	// Leave capacity for Home, Survey and other short requests.
	slots := make(chan struct{}, 8)
	mux.HandleFunc("GET "+consolePath, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RequestURI() != consolePath || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		if origins := r.Header.Values("Origin"); len(origins) != 1 || origins[0] != origin {
			http.Error(w, "same origin required", http.StatusForbidden)
			return
		}
		if srv.draining.Load() {
			http.Error(w, "server shutting down", http.StatusServiceUnavailable)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "console busy", http.StatusServiceUnavailable)
			return
		}
		conn, err := srv.upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		conn.SetReadLimit(128)
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		kind, raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		id, ok := tickets.consume(string(raw), time.Now())
		if kind != websocket.TextMessage || !ok {
			_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(1008, "console ticket refused"), time.Now().Add(time.Second))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), welcomeWait)
		current, err := srv.game.ValidateSession(ctx, id)
		cancel()
		if err != nil || !current {
			_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(1008, "session unavailable"), time.Now().Add(time.Second))
			return
		}
		srv.runPlayerSocket(conn, id, true)
	})
}

func (srv *Server) loopbackBrowser(host string) http.Handler {
	mux := http.NewServeMux()
	srv.registerBrowserGame(mux, "http://"+host, "gb/loopback-browser/read-only/v1\x00"+host)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Host != host || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.EscapedPath() != r.URL.Path ||
			strings.Contains(r.URL.Path, "//") || strings.Contains(r.URL.Path, "/.") {
			http.NotFound(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
