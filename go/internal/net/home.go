package net

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/phreddrick/GB/go/internal/browserapi"
	"github.com/phreddrick/GB/go/internal/engine"
	"github.com/phreddrick/GB/go/internal/model"
)

const universePath = "/api/v1/me/universe"
const profilePath = "/api/v1/me/race-profile"
const surveyPattern = "/api/v1/me/home-system/planets/{orbit}/survey"

func (srv *Server) handleHomeRead(w http.ResponseWriter, r *http.Request) {
	srv.playerViewRead(w, r, []byte(srv.cfg.JWTSecret))
}

func (srv *Server) playerViewRead(w http.ResponseWriter, r *http.Request, key []byte) {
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
	timeout := welcomeWait
	if r.URL.Path == browserapi.Completion {
		timeout = 750 * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	opts := engine.MapOptions{
		Orders:      r.Header.Get(browserapi.MapOrdersHeader) == "1",
		ProbeOrders: r.Header.Get(browserapi.ProbeOrdersHeader) == "1",
		ProbeFuel:   r.Header.Get(browserapi.ProbeFuelHeader) == "1",
		Ships:       r.Header.Get(browserapi.MapShipsHeader) == "1",
		ShipDetails: r.Header.Get(browserapi.ShipDetailsHeader) == "1",
		OrbitTypes:  r.Header.Get(browserapi.OrbitTypesHeader) == "1",
		Unexplored:  r.Header.Get(browserapi.UnexploredHeader) == "1",
	}
	var view any
	selected := r.PathValue("orbit")
	switch {
	case r.URL.Path == browserapi.Completion:
		if !browserapi.ValidPath(r) || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			http.Error(w, "unexpected completion input", http.StatusBadRequest)
			return
		}
		view, err = srv.game.BrowserCompletion(ctx, claims.identity())
	case r.URL.Path == browserapi.Chart:
		opts.ShipRoutes = r.Header.Get(browserapi.ShipRoutesHeader) == "1"
		opts.Settlements = r.Header.Get(browserapi.SettlementsHeader) == "1"
		opts.StarNames = r.Header.Get(browserapi.StarNamesHeader) == "1"
		view, err = srv.game.SystemChart(ctx, claims.identity(), opts)
	case r.URL.Path == browserapi.Help || r.PathValue("topic") != "":
		if !browserapi.ValidPath(r) {
			http.NotFound(w, r)
			return
		}
		view, err = srv.game.BrowserHelp(ctx, claims.identity(), r.PathValue("topic"))
	case r.PathValue("system") != "" || strings.HasSuffix(r.URL.Path, "/surface"):
		if !browserapi.ValidPath(r) {
			http.NotFound(w, r)
			return
		}
		var system *int
		if raw := r.PathValue("system"); raw != "" {
			n, _ := strconv.Atoi(raw)
			system = &n
		}
		if selected != "" {
			orbit, _ := strconv.Atoi(selected)
			opts.SectorCivilians = r.Header.Get(browserapi.SectorCiviliansHeader) == "1"
			view, err = srv.game.SurfaceMap(ctx, claims.identity(), system, orbit, opts)
		} else {
			opts.SystemHazards = r.Header.Get(browserapi.SystemHazardsHeader) == "1"
			opts.OrbitNames = r.Header.Get(browserapi.OrbitNamesHeader) == "1"
			opts.StarOrbit = r.Header.Get(browserapi.StarOrbitHeader) == "1"
			view, err = srv.game.SystemMap(ctx, claims.identity(), *system, opts)
		}
	case r.URL.Path == universePath:
		view, err = srv.game.UniverseView(ctx, claims.identity())
	case r.URL.Path == profilePath:
		view, err = srv.game.RaceProfile(ctx, claims.identity())
	case selected != "":
		orbit, parseErr := strconv.Atoi(selected)
		if parseErr != nil || orbit < 1 || orbit > model.MaxPlanets || strconv.Itoa(orbit) != selected {
			http.NotFound(w, r)
			return
		}
		view, err = srv.game.PlanetSurvey(ctx, claims.identity(), orbit)
	case r.URL.Path == "/api/v1/me/home-system":
		view, err = srv.game.HomeSystem(ctx, claims.identity(), r.Header.Get(browserapi.OrbitTypesHeader) == "1")
	default:
		http.NotFound(w, r)
		return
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
		http.Error(w, "game view unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, view)
}
