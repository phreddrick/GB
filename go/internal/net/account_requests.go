package net

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/phreddrick/GB/go/internal/browseraccount"
	"github.com/phreddrick/GB/go/internal/wirejson"
)

func (srv *Server) registerAccountRequest(mux *http.ServeMux, origin string, store *browseraccount.Store) {
	mux.HandleFunc("POST "+browseraccount.RequestPath, func(w http.ResponseWriter, r *http.Request) {
		origins := r.Header.Values("Origin")
		if len(origins) != 1 || origins[0] != origin {
			http.Error(w, "same origin required", http.StatusForbidden)
			return
		}
		media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if media != "application/json" {
			http.Error(w, "expected JSON", http.StatusUnsupportedMediaType)
			return
		}
		var in struct {
			Username string                `json:"username"`
			Password string                `json:"password"`
			Target   browseraccount.Target `json:"target"`
		}
		raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
		if e != nil || wirejson.Decode(raw, &in) != nil || !in.Target.Valid() || (in.Target.Intent != "account" && in.Target.GameID != srv.game.Status().Universe.GameID()) {
			http.Error(w, "invalid request context", http.StatusBadRequest)
			return
		}
		select {
		case srv.accountChecks <- struct{}{}:
			defer func() { <-srv.accountChecks }()
		default:
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		if !srv.allowAccountRequest(time.Now()) {
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		receipt, err := store.Submit(in.Username, in.Password, in.Target)
		if err != nil {
			if errors.Is(err, browseraccount.ErrConflict) {
				http.Error(w, "invalid request", http.StatusBadRequest)
			} else {
				http.Error(w, "accounts unavailable", http.StatusServiceUnavailable)
			}
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"received": true, "receipt": receipt})
	})
}

// One process-wide allowance shared by hosted and loopback listeners.
func (srv *Server) allowAccountRequest(now time.Time) bool {
	srv.requestMu.Lock()
	defer srv.requestMu.Unlock()
	if !now.Before(srv.requestWindow) {
		srv.requestWindow = now.Add(time.Minute)
		srv.requestCount = 0
	}
	if srv.requestCount >= 12 {
		return false
	}
	srv.requestCount++
	return true
}
