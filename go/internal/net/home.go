package net

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/phreddrick/GB/go/internal/engine"
	"github.com/phreddrick/GB/go/internal/model"
)

const surveyPattern = "/api/v1/me/home-system/planets/{orbit}/survey"

func (srv *Server) handleHomeRead(w http.ResponseWriter, r *http.Request) {
	srv.homeRead(w, r, []byte(srv.cfg.JWTSecret))
}

func (srv *Server) homeRead(w http.ResponseWriter, r *http.Request, key []byte) {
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
	claims, err := parseToken(key, token)
	if err != nil {
		http.Error(w, "sign in required", http.StatusUnauthorized)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), welcomeWait)
	defer cancel()
	var view any
	if selected := r.PathValue("orbit"); selected != "" {
		orbit, parseErr := strconv.Atoi(selected)
		if parseErr != nil || orbit < 1 || orbit > model.MaxPlanets || strconv.Itoa(orbit) != selected {
			http.NotFound(w, r)
			return
		}
		view, err = srv.game.PlanetSurvey(ctx, claims.identity(), orbit)
	} else {
		view, err = srv.game.HomeSystem(ctx, claims.identity())
	}
	if errors.Is(err, engine.ErrSurveyNotFound) {
		http.NotFound(w, r)
		return
	}
	if errors.Is(err, engine.ErrSessionRevoked) {
		http.Error(w, "sign in required", http.StatusUnauthorized)
		return
	}
	if err != nil || srv.draining.Load() {
		http.Error(w, "home system unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, view)
}
