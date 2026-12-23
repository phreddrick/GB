package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
	"github.com/phreddrick/GB/go/internal/universe"
	"golang.org/x/crypto/bcrypt"
)

func TestCommandAdmissionAuthenticatedTransport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "authority.db")
	seedCommandAdmission(t, path)
	config := filepath.Join(t.TempDir(), "command-admission.json")
	if err := os.WriteFile(config, []byte(`{"dissolve":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	s := startServer(t, path, map[string]string{"GB_CONFIG": config})
	playerToken := s.login("Player", "fixture-password")
	player := s.connect(playerToken)
	guest := s.connect(s.login("Guest", "fixture-password"))
	god := s.connect(s.login("Steward", "fixture-password"))
	for _, conn := range []*websocket.Conn{player, guest, god} {
		readUntil(t, conn, "Welcome back", 2*time.Second)
	}
	write := func(conn *websocket.Conn, text string) {
		t.Helper()
		if err := conn.WriteMessage(websocket.TextMessage, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}

	// The leader is online while the addressed deputy is still offline. A
	// later command on the same connection is the delivery-order barrier.
	write(guest, "send Player 1 DeputyMailboxMarker")
	readUntil(t, guest, "Message sent", 2*time.Second)
	write(player, "broadcast LeaderBarrier")
	if got := readUntil(t, player, "LeaderBarrier", 2*time.Second); strings.Contains(got, "DeputyMailboxMarker") {
		t.Fatal("a private deputy telegram reached the online leader")
	}
	status, body := playerLogin(t, s, `{"race":"Player","governor":1,"race_password":"fixture-password","governor_password":"fixture-deputy"}`)
	var login struct{ Token string }
	if status != http.StatusOK || json.Unmarshal(body, &login) != nil || login.Token == "" {
		t.Fatalf("fixture deputy login: HTTP %d", status)
	}
	deputy := s.connect(login.Token)
	readUntil(t, deputy, "Welcome back", 2*time.Second)
	write(deputy, "read")
	readUntil(t, deputy, "DeputyMailboxMarker", 2*time.Second)
	write(deputy, "decl war Guest")
	readUntil(t, deputy, "Only the race leader", 2*time.Second)
	write(deputy, "bro MixedCase deputy marker")
	if got := readUntil(t, guest, "MixedCase deputy marker", 2*time.Second); strings.Contains(got, "war") {
		t.Fatal("denied declaration notified the recipient")
	}

	write(player, "cs Fixture")
	write(player, "name planet Restricted")
	readUntil(t, player, "Renaming a planet requires God privilege", 2*time.Second)
	write(player, "cs")
	write(player, "sho restricted message")
	readUntil(t, player, "God privilege", 2*time.Second)
	write(player, "b ambiguous message")
	readUntil(t, player, "Ambiguous command", 2*time.Second)
	write(guest, "fir")
	readUntil(t, guest, "Guest races", 2*time.Second)
	write(guest, "dissolve confirm")
	readUntil(t, guest, "Guest races", 2*time.Second)
	write(god, "who")
	before := readUntil(t, god, "Steward", 2*time.Second)
	if strings.Contains(before, "restricted message") || strings.Contains(before, "ambiguous message") ||
		strings.Contains(before, "has dissolved") {
		t.Fatal("unauthorized output crossed the WebSocket audience boundary")
	}

	write(player, "announce local message")
	readUntil(t, guest, "local message", 2*time.Second)
	write(god, "shout authorized message")
	onPlayer := readUntil(t, player, "authorized message", 2*time.Second)
	otherStar := readUntil(t, god, "authorized message", 2*time.Second)
	if strings.Contains(onPlayer, "local message") || strings.Contains(otherStar, "local message") {
		t.Fatal("scoped announcement reached the sender or a different star")
	}

	write(guest, "toggle gag")
	readUntil(t, guest, "gag is now ON", 2*time.Second)
	write(player, "broadcast gagged recipient")
	readUntil(t, god, "gagged recipient", 2*time.Second)
	write(god, "shout audible despite gag")
	if got := readUntil(t, guest, "audible despite gag", 2*time.Second); strings.Contains(got, "gagged recipient") {
		t.Fatal("broadcast crossed the gag boundary")
	}
	write(guest, "toggle gag")
	readUntil(t, guest, "gag is now OFF", 2*time.Second)
	write(player, "broadcast explicit broadcast")
	readUntil(t, guest, "explicit broadcast", 2*time.Second)
	readUntil(t, god, "explicit broadcast", 2*time.Second)
	write(player, "c /")
	write(player, "announce no global fallback")
	readUntil(t, player, "Choose a star scope", 2*time.Second)
	write(player, "dissolve confirm")
	readUntil(t, god, "Race Player has dissolved!", 2*time.Second)

	// Revocation happens on the actor. Both the old text transport credential
	// and the Home HTTP credential are the same previously valid token.
	stale, response, err := websocket.DefaultDialer.Dial("ws://"+s.addr+"/ws?token="+playerToken, nil)
	if stale != nil {
		_ = stale.Close()
	}
	if response != nil {
		_ = response.Body.Close()
	}
	if err == nil || response == nil || response.StatusCode != http.StatusUnauthorized {
		t.Fatal("revoked token was not refused by the WebSocket handshake")
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+s.addr+"/api/v1/me/home-system", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+playerToken)
	reply, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = reply.Body.Close()
	if reply.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked token on Home HTTP: %d", reply.StatusCode)
	}
}

func seedCommandAdmission(t *testing.T, path string) {
	t.Helper()
	store, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if _, err = universe.Init(store, universe.Params{Stars: 2, MinPlanets: 1, MaxPlanets: 1}, 413, "command admission fixture", time.Now()); err != nil {
		t.Fatal(err)
	}
	password, err := bcrypt.GenerateFromPassword([]byte("fixture-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"Player", "Guest", "Steward"} {
		star := uint8(0)
		if i == 2 {
			star = 1
		}
		race := &model.Race{PlayerNum: i + 1, Name: name, Password: string(password), God: i == 2, Guest: i == 1}
		race.Governor[0] = model.Governor{Active: true, DefLevel: model.LevelStar, DefSystem: star}
		if i == 0 {
			deputyPassword, err := bcrypt.GenerateFromPassword([]byte("fixture-deputy"), bcrypt.MinCost)
			if err != nil {
				t.Fatal(err)
			}
			race.Governors = 1
			race.Governor[1] = model.Governor{Active: true, Password: string(deputyPassword), DefLevel: model.LevelStar}
		}
		if err = store.PutRace(race); err != nil {
			t.Fatal(err)
		}
		system, err := store.GetStar(star)
		if err != nil {
			t.Fatal(err)
		}
		system.SetInhabited(i + 1)
		system.SetExplored(i + 1)
		if err = store.PutStar(system); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			planet, err := store.GetPlanet(star, 0)
			if err != nil {
				t.Fatal(err)
			}
			planet.Info[0].Explored = true
			system.PlanetNames[0] = "Fixture"
			if err = store.PutStar(system); err != nil {
				t.Fatal(err)
			}
			if err = store.PutPlanet(planet); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestPlayerHelpTerminalWithoutDocs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "help.db")
	seedCommandAdmission(t, path)
	s := startServer(t, path, map[string]string{"GB_DOCS_DIR": filepath.Join(t.TempDir(), "absent")})
	for _, tc := range []struct {
		name, command, want, forbidden string
	}{
		{"Player", "help", "Available commands:\n", "shout"},
		{"Player", "h c", "Usage: cs [place]", "No help available"},
		{"Player", "help su", "planet your race has explored", "No help available"},
		{"Player", "help la", "Ambiguous help topic", "Usage: land"},
		{"Player", "help assault", "Unknown help topic", "Usage: assault"},
		{"Guest", "help fir", "Guest races", "Usage: fire"},
		{"Steward", "help sho", "Usage: shout", "unavailable"},
	} {
		t.Run(tc.name+"/"+tc.command, func(t *testing.T) {
			conn := s.connect(s.login(tc.name, "fixture-password"))
			defer func() { _ = conn.Close() }()
			readUntil(t, conn, "Welcome back", 2*time.Second)
			if err := conn.WriteMessage(websocket.TextMessage, []byte(tc.command)); err != nil {
				t.Fatal(err)
			}
			if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
				t.Fatal(err)
			}
			kind, raw, err := conn.ReadMessage()
			if got := string(raw); err != nil || kind != websocket.TextMessage || !strings.Contains(got, tc.want) || strings.Contains(got, tc.forbidden) {
				t.Fatalf("terminal help frame type=%d payload=%q err=%v", kind, got, err)
			}
		})
	}
}

func TestCommandAdmissionCLI(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cli.db")
	seedCommandAdmission(t, path)
	s := startServer(t, path, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(binDir, "gb-client"), "-server", s.addr, "-race", "Guest", "-password", "fixture-password") //nolint:gosec // G204: locally built fixture CLI
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = input.Close(); _ = cmd.Wait() }()
	if _, err := io.WriteString(input, "b AmbiguousMarker\nFiR\nBrO MiXeDBarrier\n"); err != nil {
		t.Fatal(err)
	}
	var ambiguous, guest bool
	scanner := bufio.NewScanner(output)
	for scanner.Scan() {
		line := scanner.Text()
		ambiguous = ambiguous || strings.Contains(line, "Ambiguous command")
		guest = guest || strings.Contains(line, "Guest races")
		if strings.Contains(line, "[Guest broadcasts]: MiXeDBarrier") {
			if !ambiguous || !guest {
				t.Fatal("CLI missed an earlier admission refusal")
			}
			return
		}
	}
	t.Fatalf("CLI did not receive the ordered reply barrier: %v", scanner.Err())
}

// A live hint is disposable. Kill the server before any recipient reads and
// prove both addressed inboxes survive without an orderly shutdown flush.
func TestPlayerTelegramColdRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mail.db")
	seedCommandAdmission(t, path)
	start := func() *server { return startServer(t, path, nil) }
	connect := func(s *server, token string) *websocket.Conn {
		ws := s.connect(token)
		readUntil(t, ws, "Welcome back", 2*time.Second)
		return ws
	}
	write := func(ws *websocket.Conn, command string) {
		t.Helper()
		if err := ws.WriteMessage(websocket.TextMessage, []byte(command)); err != nil {
			t.Fatal(err)
		}
	}
	s := start()
	leader := connect(s, s.login("Player", "fixture-password"))
	sender := connect(s, s.login("Guest", "fixture-password"))
	const marker = "UnreadAcrossCrash"
	write(sender, "send Player "+marker)
	if frames := readUntil(t, leader, "has sent you a telegram", 2*time.Second); strings.Contains(frames, marker) {
		t.Fatal("live hint disclosed the telegram body")
	}
	_ = leader.Close()
	readUntil(t, sender, "Message sent", 2*time.Second)
	s.killHard()

	s = start()
	leader = connect(s, s.login("Player", "fixture-password"))
	status, body := playerLogin(t, s, `{"race":"Player","governor":1,"race_password":"fixture-password","governor_password":"fixture-deputy"}`)
	var login struct{ Token string }
	if status != http.StatusOK || json.Unmarshal(body, &login) != nil || login.Token == "" {
		t.Fatal("deputy login failed")
	}
	deputy := connect(s, login.Token)
	for _, ws := range []*websocket.Conn{leader, deputy} {
		write(ws, "read telegram")
		readUntil(t, ws, marker, 2*time.Second)
		write(ws, "read")
		if rest := readUntil(t, ws, "None.", 2*time.Second); strings.Contains(rest, marker) {
			t.Fatal("extra inbox copy after read")
		}
	}
}
