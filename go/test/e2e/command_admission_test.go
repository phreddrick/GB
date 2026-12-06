package e2e

import (
	"net/http"
	"os"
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
	}
}
