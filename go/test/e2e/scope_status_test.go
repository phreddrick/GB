package e2e

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
	gbnet "github.com/phreddrick/GB/go/internal/net"
)

func seedScopeStatus(t *testing.T, path string) (system, planet string) {
	t.Helper()
	seedCommandAdmission(t, path)
	store, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	}()
	player, err := store.GetRace(1)
	if err != nil {
		t.Fatal(err)
	}
	player.Governors = 1
	player.Governor[1] = model.Governor{Active: true, Password: player.Password}
	if err := store.PutRace(player); err != nil {
		t.Fatal(err)
	}
	star, err := store.GetStar(0)
	if err != nil {
		t.Fatal(err)
	}
	star.AP[0], star.AP[1], star.Ships = 2, 9, 77
	if err := store.PutStar(star); err != nil {
		t.Fatal(err)
	}
	global, err := store.GetStarData()
	if err != nil {
		t.Fatal(err)
	}
	global.AP[0], global.AP[1] = 11, 12
	if err := store.PutStarData(global); err != nil {
		t.Fatal(err)
	}
	world, err := store.GetPlanet(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	world.Info[0].Resource = 3
	world.Info[0].Explored = true
	if err := store.PutPlanet(world); err != nil {
		t.Fatal(err)
	}
	ship := &model.Ship{Number: 77, Type: model.StypeShuttle, Owner: 1, Race: 1, Alive: true,
		Active: true, Fuel: 3, MaxFuel: 10, WhatOrbits: model.LevelStar, WhatDest: model.LevelUniv}
	if err := store.PutShip(ship); err != nil {
		t.Fatal(err)
	}
	return "/" + star.Name, star.PlanetNames[0]
}

func scopeSocket(t *testing.T, s *server, race string, deputy, subscribe bool) *websocket.Conn {
	t.Helper()
	gov := "0"
	if deputy {
		gov = "1"
	}
	origin := "http://" + s.addr
	const path = "/api/browser"
	body := `{"race":"` + race + `","governor":` + gov + `,"password":"fixture-password"}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, origin+path+"/auth/login", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", origin)
	req.Header.Set("X-GB-Console", "1")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var login struct {
		Ticket string `json:"command_ticket"`
	}
	err = json.NewDecoder(resp.Body).Decode(&login)
	_ = resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || login.Ticket == "" {
		t.Fatalf("console ticket: HTTP %d, err %v", resp.StatusCode, err)
	}
	dialer := *websocket.DefaultDialer
	var protocol string
	if subscribe {
		protocol = gbnet.ScopeStatusProtocol
		dialer.Subprotocols = []string{protocol}
	}
	conn, response, err := dialer.Dial("ws://"+s.addr+path+"/api/v1/me/console", http.Header{"Origin": {origin}})
	if response != nil {
		_ = response.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if conn.Subprotocol() != protocol {
		t.Fatalf("subprotocol %q, want %q", conn.Subprotocol(), protocol)
	}
	writeScopeCommand(t, conn, login.Ticket)
	kind, data := scopeFrame(t, conn)
	if kind != websocket.TextMessage || !strings.Contains(string(data), "Welcome back") {
		t.Fatalf("first socket frame kind %d does not welcome", kind)
	}
	return conn
}

func writeScopeCommand(t *testing.T, conn *websocket.Conn, text string) {
	t.Helper()
	if err := conn.WriteMessage(websocket.TextMessage, []byte(text)); err != nil {
		t.Fatal(err)
	}
}

func scopeFrame(t *testing.T, conn *websocket.Conn) (int, []byte) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	kind, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	return kind, data
}

func expectScopeFrame(t *testing.T, conn *websocket.Conn, boundary, scope, path, pool string, available, durable uint8) {
	t.Helper()
	k, data := scopeFrame(t, conn)
	var status gbnet.ScopeStatus
	if k != websocket.BinaryMessage || len(data) < 2 || data[0] != 2 || json.Unmarshal(data[1:], &status) != nil {
		t.Fatalf("expected scope frame, got kind %d data %q", k, data)
	}
	if status.Boundary != boundary || status.Scope != scope || status.Path != path || status.Pool != pool ||
		status.AvailableAP == nil || *status.AvailableAP != available ||
		status.DurableAP == nil || *status.DurableAP != durable {
		t.Fatalf("unexpected scope frame: %s", data[1:])
	}
}

func expectConsoleDone(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	if k, data := scopeFrame(t, conn); k != websocket.BinaryMessage || len(data) != 0 {
		t.Fatalf("expected empty completion, got %d %q", k, data)
	}
}

func TestScopeStatusProcessAndWire(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scope.db")
	system, planet := seedScopeStatus(t, path)
	server := startServer(t, path, nil)
	player := scopeSocket(t, server, "Player", false, true)
	expectScopeFrame(t, player, "welcome", "star", system, "star", 2, 2)
	expectConsoleDone(t, player)
	other := scopeSocket(t, server, "Guest", false, true)
	expectScopeFrame(t, other, "welcome", "star", system, "star", 9, 9)
	expectConsoleDone(t, other)
	deputy := scopeSocket(t, server, "Player", true, true)
	expectScopeFrame(t, deputy, "welcome", "universe", "/", "universe", 11, 11)
	expectConsoleDone(t, deputy)
	legacy := scopeSocket(t, server, "Player", true, false)
	expectConsoleDone(t, legacy)

	token := server.login("Player", "fixture-password")
	terminal := terminalScopeSocket(t, server, token)
	readUntil(t, terminal, "Welcome back", time.Second)
	if kind, data := scopeFrame(t, terminal); kind != websocket.TextMessage || !strings.Contains(string(data), "[2] "+system) {
		t.Fatalf("terminal prompt kind %d %q", kind, data)
	}
	planPath := system + "/" + planet
	writeScopeCommand(t, player, "cs "+planPath)
	expectScopeFrame(t, player, "command", "planet", planPath, "star", 2, 2)
	expectConsoleDone(t, player)

	writeScopeCommand(t, player, "transfer 2 r 1")
	if k, data := scopeFrame(t, player); k != websocket.TextMessage || !strings.Contains(string(data), "1 resources transferred") {
		t.Fatalf("transfer reply kind %d %q", k, data)
	}
	expectScopeFrame(t, player, "command", "planet", planPath, "star", 1, 1)
	expectConsoleDone(t, player)

	writeScopeCommand(t, player, "cs #77")
	expectScopeFrame(t, player, "command", "ship", system+"/#77", "star", 1, 1)
	expectConsoleDone(t, player)
	writeScopeCommand(t, player, "cs "+planPath)
	expectScopeFrame(t, player, "command", "planet", planPath, "star", 1, 1)
	expectConsoleDone(t, player)
	writeScopeCommand(t, player, "mobilize 5")
	if k, data := scopeFrame(t, player); k != websocket.TextMessage || !strings.Contains(string(data), "Mobilization target set") {
		t.Fatalf("mobilize reply kind %d %q", k, data)
	}
	expectScopeFrame(t, player, "command", "planet", planPath, "star", 0, 1)
	expectConsoleDone(t, player)
	writeScopeCommand(t, player, "mobilize 5")
	if k, data := scopeFrame(t, player); k != websocket.BinaryMessage || len(data) == 0 || data[0] != 1 || !strings.Contains(string(data), "action points") {
		t.Fatalf("AP refusal notice kind %d %q", k, data)
	}
	expectScopeFrame(t, player, "command", "planet", planPath, "star", 0, 1)
	expectConsoleDone(t, player)

	// Reconnecting to an existing actor keeps that governor's scope.
	reconnected := scopeSocket(t, server, "Player", false, true)
	expectScopeFrame(t, reconnected, "welcome", "planet", planPath, "star", 0, 1)
	expectConsoleDone(t, reconnected)
	// A legacy socket's existing empty completion is still the next frame.
	writeScopeCommand(t, legacy, "cs /")
	expectConsoleDone(t, legacy)

	if got := server.signal(syscall.SIGTERM, 15*time.Second); got != 0 {
		t.Fatalf("shutdown exited %d", got)
	}
	store, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	star, err := store.GetStar(0)
	if err != nil || star == nil || star.AP[0] != 0 || star.AP[1] != 9 {
		t.Fatalf("cold AP differs after shutdown: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	restarted := startServer(t, path, nil)
	// The old bearer has a valid revision and has not logged in to this actor.
	tokenReconnect := terminalScopeSocket(t, restarted, token)
	readUntil(t, tokenReconnect, "Welcome back", time.Second)
	if kind, data := scopeFrame(t, tokenReconnect); kind != websocket.TextMessage || !strings.Contains(string(data), "[0] "+system) {
		t.Fatalf("old token did not restore the saved home scope after restart: %d %q", kind, data)
	}
	restart := scopeSocket(t, restarted, "Player", false, true)
	expectScopeFrame(t, restart, "welcome", "star", system, "star", 0, 0)
	expectConsoleDone(t, restart)
}

func terminalScopeSocket(t *testing.T, s *server, token string) *websocket.Conn {
	t.Helper()
	conn, response, err := (&websocket.Dialer{Subprotocols: []string{gbnet.ScopeStatusProtocol}}).Dial(
		"ws://"+s.addr+"/ws?token="+token, nil)
	if response != nil {
		_ = response.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func TestScopeStatusScheduledSegment(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scheduled-scope.db")
	system, planet := seedScopeStatus(t, path)
	// Build binaries before setting the clock deadline.
	_, _ = binaries(t)
	store, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := store.PutSchedule(&db.ScheduleRecord{
		NextUpdate: now.Add(time.Hour), NextSegment: now.Add(4 * time.Second),
		UpdateMinutes: 60, MovesPerUpdate: 3, SavedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	server := startServer(t, path, nil)
	player := scopeSocket(t, server, "Player", false, true)
	expectScopeFrame(t, player, "welcome", "star", system, "star", 2, 2)
	expectConsoleDone(t, player)
	planPath := system + "/" + planet
	writeScopeCommand(t, player, "cs "+planPath)
	expectScopeFrame(t, player, "command", "planet", planPath, "star", 2, 2)
	expectConsoleDone(t, player)
	writeScopeCommand(t, player, "mobilize 5")
	kind, payload := scopeFrame(t, player)
	if kind != websocket.TextMessage || !strings.Contains(string(payload), "Mobilization target set") {
		t.Fatalf("mobilize reply kind %d %q", kind, payload)
	}
	expectScopeFrame(t, player, "command", "planet", planPath, "star", 1, 2)
	expectConsoleDone(t, player)
	for range 3 {
		kind, payload = scopeFrame(t, player)
		if kind != websocket.BinaryMessage || len(payload) == 0 || payload[0] != 1 {
			t.Fatalf("turn notice kind %d %q", kind, payload)
		}
	}
	expectScopeFrame(t, player, "turn", "planet", planPath, "star", 1, 1)
	if st := server.status().Status; st.NumUpdates != 0 || st.NumSegments != 1 {
		t.Fatalf("unexpected scheduled counters %d/%d", st.NumUpdates, st.NumSegments)
	}
}
