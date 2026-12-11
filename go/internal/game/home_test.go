package game

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/engine"
	"github.com/phreddrick/GB/go/internal/model"
	gbnet "github.com/phreddrick/GB/go/internal/net"
)

func TestHomeSystemActorProjection(t *testing.T) {
	f := newEnrollmentActor(t)
	a := enrollActor(t, f, actorEnrollmentRequest("operator")).Placement
	b := enrollActor(t, f, actorEnrollmentRequest("account-2")).Placement
	cfg := *f.cfg
	cfg.Host = "127.0.0.1"
	server := httptest.NewServer(gbnet.New(&cfg, f.state, gbnet.Options{}).Handler())
	defer server.Close()
	login := func() string {
		body := `{"race":"operator species","race_password":"fixture-r","governor_password":"fixture-g","governor":0}`
		res, err := http.Post(server.URL+"/auth/login", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		var result struct{ Token string }
		if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&result) != nil || result.Token == "" {
			t.Fatal("dual sign-in failed")
		}
		return result.Token
	}
	read := func(token string, want int, includeTypes bool) engine.HomeView {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, server.URL+"/api/v1/me/home-system", nil)
		if err != nil {
			t.Fatal(err)
		}
		if includeTypes {
			req.Header.Set("X-GB-Orbit-Types", "1")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != want || res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("read status %d, want %d", res.StatusCode, want)
		}
		var view engine.HomeView
		if want == 200 {
			decoder := json.NewDecoder(res.Body)
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&view); err != nil {
				t.Fatal(err)
			}
		}
		return view
	}
	token := login()
	read("", 401, true)
	read("invalid", 401, true)
	if a.Star == b.Star {
		t.Fatal("expected independent home systems")
	}
	onEnrollmentActor(t, f, func() {
		// The first player is God and has visited the other star. Neither
		// grants the browser a broader view. The working directory is foreign.
		f.state.stars[b.Star].SetExplored(a.Player)
		f.state.dirs[0][0].StarNum = b.Star
		f.state.stars[a.Star].Name = "Aster"
		home := f.state.stars[a.Star]
		for n, pl := range f.state.planets[a.Star] {
			pl.Info[0].Explored = n == a.Planet
			home.PlanetNames[n] = "Undisclosed"
		}
		home.PlanetNames[a.Planet] = "Hearth"
		f.state.planets[a.Star][a.Planet].Type = model.PlanetGasGiant
		// Place a foreign ship at the caller's home alongside the visible one.
		other := f.state.ships[b.GovernmentShip]
		other.StOrbits, other.PNumOrbits, other.Name = a.Star, a.Planet, "Private vessel"
	})
	before := actorEnrollmentSnapshot(t, f)
	view := read(token, 200, true)
	if view.Race != "operator species" || view.System == nil || view.System.Name != "Aster" ||
		len(view.System.Planets) != 1 || view.System.Planets[0].Name != "Hearth" || view.System.Planets[0].Type != "Jovian" || !view.System.Planets[0].Home ||
		len(view.System.Ships) != 1 || view.System.Ships[0].Number != a.GovernmentShip {
		t.Fatal("incorrect projection")
	}
	legacy := read(token, 200, false)
	if legacy.System == nil || len(legacy.System.Planets) != 1 || legacy.System.Planets[0].Type != "" {
		t.Fatal("unexpected legacy home planet")
	}
	if actorEnrollmentSnapshot(t, f) != before {
		t.Fatal("view modified actor state")
	}

	// The same signed credential is checked afresh for every survey.
	surveyStatus := func(credential string, want int) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/api/v1/me/home-system/planets/%d/survey", server.URL, int(a.Planet)+1), nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+credential)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != want || res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("survey status %d, want %d", res.StatusCode, want)
		}
	}
	surveyStatus("invalid", 401)
	surveyStatus(token, 200)
	onEnrollmentActor(t, f, func() { f.state.races[0].Governor[0].HomeLevel = model.LevelUniv })
	surveyStatus(token, 404)
	if read(token, 200, true).System != nil {
		t.Fatal("missing home selected star zero")
	}
	onEnrollmentActor(t, f, func() { f.state.races[0].Governor[0].Password = f.state.races[0].Password })
	surveyStatus(token, 401)
	read(token, 401, true)
	onEnrollmentActor(t, f, func() { f.state.races[0].Governor[0].Active = false })
	read(token, 401, true)
}

func TestHomeSystemDuringUpdates(t *testing.T) {
	f := newEnrollmentActor(t)
	a := enrollActor(t, f, actorEnrollmentRequest("operator")).Placement
	_ = enrollActor(t, f, actorEnrollmentRequest("account-2"))
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	login, err := f.state.AuthenticateDual(ctx, "operator species", "fixture-r", "fixture-g", 0)
	if err != nil || !login.OK {
		t.Fatal("fixture authentication failed")
	}
	ident := gbnet.Identity{PlayerNum: a.Player, Governor: 0, God: true, Revision: login.Revision, ExpiresAt: time.Now().Add(time.Hour).Unix()}
	entered, release := make(chan struct{}), make(chan struct{})
	onEnrollmentActor(t, f, func() { f.state.testHooks.beforeTurn = func(turnKind) { close(entered); <-release } })
	update := make(chan error, 1)
	go func() { update <- f.state.TriggerUpdate(ctx) }()
	<-entered
	wait, stopWaiting := context.WithTimeout(ctx, 50*time.Millisecond)
	blocked, busy := f.state.HomeSystem(wait, ident, true)
	stopWaiting()
	close(release)
	if !errors.Is(busy, ErrNotExecuted) || blocked.System != nil {
		t.Fatal("a blocked turn must never serve a partial world", busy)
	}
	for i := 0; i < 30; i++ {
		v, err := f.state.HomeSystem(ctx, ident, true)
		if err != nil || v.System == nil || len(v.System.Ships) != 1 || v.System.Ships[0].Number != a.GovernmentShip || v.System.Ships[0].Name == "client-only" || v.System.Planets[0].Name == "client-only" {
			t.Fatalf("read during update: %v", err)
		}
		// Returned slices are owned by the reader even after the next actor admission.
		v.System.Ships[0].Name = "client-only"
		v.System.Planets[0].Name = "client-only"
	}
	if err := <-update; err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*gbnet.Identity){
		func(i *gbnet.Identity) { i.ExpiresAt = 1 }, func(i *gbnet.Identity) { i.Revision = "" }, func(i *gbnet.Identity) { i.PlayerNum = 2 },
	} {
		bad := ident
		mutate(&bad)
		if v, err := f.state.HomeSystem(ctx, bad, true); !errors.Is(err, ErrSessionRevoked) || v.System != nil {
			t.Fatal("invalid identity admitted")
		}
	}
}

// Exercise delegated scope and revoke an already-issued identity while its read
// waits behind the actor. The authority change and response cannot pass each other.
func TestHomeSystemGovernorRevisionAtAdmission(t *testing.T) {
	f := newEnrollmentActor(t)
	a := enrollActor(t, f, actorEnrollmentRequest("operator")).Placement
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	onEnrollmentActor(t, f, func() {
		r := f.state.races[0]
		r.Governor[1] = r.Governor[0]
		r.Governors = 1
	})
	login, err := f.state.AuthenticateDual(ctx, "operator species", "fixture-r", "fixture-g", 1)
	if err != nil || !login.OK {
		t.Fatal("delegated login failed")
	}
	id := gbnet.Identity{PlayerNum: 1, Governor: 1, God: true, Revision: login.Revision, ExpiresAt: time.Now().Add(time.Hour).Unix()}
	view, err := f.state.HomeSystem(ctx, id, true)
	if err != nil || view.System != nil {
		t.Fatal("unassigned governor saw system")
	}
	onEnrollmentActor(t, f, func() { f.state.stars[a.Star].Governor[0] = 1 })
	view, err = f.state.HomeSystem(ctx, id, true)
	if err != nil || view.System == nil || len(view.System.Ships) != 0 {
		t.Fatal("another governor's ship appeared")
	}
	onEnrollmentActor(t, f, func() { f.state.ships[a.GovernmentShip].Governor = 1 })
	view, err = f.state.HomeSystem(ctx, id, true)
	if err != nil || view.System == nil || len(view.System.Ships) != 1 {
		t.Fatal("assigned ship missing")
	}

	entered, release := make(chan struct{}), make(chan struct{})
	changed := make(chan error, 1)
	go func() {
		changed <- f.state.request(ctx, opTest, func() error {
			close(entered)
			<-release
			f.state.races[0].Governor[1].Active = false
			return nil
		})
	}()
	<-entered
	result := make(chan error, 1)
	go func() {
		v, e := f.state.HomeSystem(ctx, id, true)
		if v.System != nil {
			e = errors.New("revoked read returned assets")
		}
		result <- e
	}()
	surveyResult := make(chan error, 1)
	go func() {
		v, err := f.state.PlanetSurvey(ctx, id, int(a.Planet)+1)
		if v.Sectors != nil {
			err = errors.New("revoked survey returned sectors")
		}
		surveyResult <- err
	}()
	for len(f.state.adminCh) < 2 && ctx.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	close(release)
	if err := <-changed; err != nil {
		t.Fatal(err)
	}
	if err := <-result; !errors.Is(err, ErrSessionRevoked) {
		t.Fatal("queued read did not observe revocation", err)
	}
	if err := <-surveyResult; !errors.Is(err, ErrSessionRevoked) {
		t.Fatal("queued survey did not observe revocation", err)
	}
}
