package net

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/phreddrick/GB/go/internal/engine"
)

func (srv *Server) handleHomeSystem(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "unexpected query", http.StatusBadRequest)
		return
	}
	token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !bearer || len(r.Header.Values("Authorization")) != 1 {
		http.Error(w, "sign in required", http.StatusUnauthorized)
		return
	}
	claims, err := srv.parseToken(token)
	if err != nil {
		http.Error(w, "sign in required", http.StatusUnauthorized)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), welcomeWait)
	defer cancel()
	view, err := srv.game.HomeSystem(ctx, claims.identity())
	if errors.Is(err, engine.ErrSessionRevoked) {
		http.Error(w, "sign in required", http.StatusUnauthorized)
		return
	}
	if err != nil {
		http.Error(w, "home system unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, view)
}
