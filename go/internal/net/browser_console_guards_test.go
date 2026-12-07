package net

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// Welcome deliberately succeeds even for an identity denied by ValidateSession.
// A test cannot mistake rejection in the welcome worker for admission policy.
type consoleGuardGame struct {
	*fakeEngine
	validations atomic.Int32
	welcomes    atomic.Int32
	notify      func()
}

func (g *consoleGuardGame) ValidateSession(_ context.Context, id Identity) (bool, error) {
	g.validations.Add(1)
	return id.Governor == 0, nil
}
func (g *consoleGuardGame) WelcomeSession(context.Context, Identity) (string, error) {
	g.welcomes.Add(1)
	return "welcome", nil
}
func (g *consoleGuardGame) HandleCommand(_ context.Context, _, _ int, _ string, s Responder) error {
	if err := s.Send("line one\n"); err != nil {
		return err
	}
	g.notify()
	return s.Send("line two\n")
}

type consoleFixture struct {
	game   *consoleGuardGame
	server *Server
	http   *httptest.Server
}

func newConsoleFixture(t *testing.T) consoleFixture {
	t.Helper()
	g := &consoleGuardGame{fakeEngine: newFakeEngine()}
	server := New(testCfg(t, nil), g, Options{})
	g.notify = func() { server.Registry().Shout("turn notice\n") }
	mux := http.NewServeMux()
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	server.registerBrowserGame(mux, ts.URL, "fixture-read")
	return consoleFixture{g, server, ts}
}

func (f consoleFixture) login(t *testing.T, governor string, origins ...string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("POST", f.http.URL+"/auth/login", strings.NewReader(`{"race":"Testers","governor":`+governor+`,"password":"pw"}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-GB-Console", "1")
	for _, origin := range origins {
		r.Header.Add("Origin", origin)
	}
	w := httptest.NewRecorder()
	f.http.Config.Handler.ServeHTTP(w, r)
	return w
}
func (f consoleFixture) socket(t *testing.T, governor string) *websocket.Conn {
	t.Helper()
	w := f.login(t, governor, f.http.URL)
	var login struct {
		Ticket string `json:"command_ticket"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &login) != nil || login.Ticket == "" {
		t.Fatal("expected ticket")
	}
	c, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(f.http.URL, "http")+consolePath, http.Header{"Origin": {f.http.URL}})
	if resp != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err := c.WriteMessage(websocket.TextMessage, []byte(login.Ticket)); err != nil {
		t.Fatal(err)
	}
	return c
}
func wantConsoleFrame(t *testing.T, c *websocket.Conn, kind int, text string) {
	t.Helper()
	k, b, err := c.ReadMessage()
	if err != nil || k != kind || string(b) != text {
		t.Fatalf("unexpected server frame kind %d (want %d), error %v", k, kind, err)
	}
}

func TestConsoleAdmissionBeforeWelcome(t *testing.T) {
	f := newConsoleFixture(t)
	denied := f.socket(t, "1")
	_, _, err := denied.ReadMessage()
	if !websocket.IsCloseError(err, websocket.ClosePolicyViolation) || f.game.validations.Load() != 1 || f.game.welcomes.Load() != 0 {
		t.Fatal("stale identity must be refused during admission before welcome")
	}
	allowed := f.socket(t, "0")
	wantConsoleFrame(t, allowed, websocket.TextMessage, "welcome")
	if f.game.validations.Load() != 2 || f.game.welcomes.Load() != 1 {
		t.Fatal("missing validated positive control")
	}
}

func TestConsoleNoticeBetweenReplyFrames(t *testing.T) {
	f := newConsoleFixture(t)
	c := f.socket(t, "0")
	wantConsoleFrame(t, c, websocket.TextMessage, "welcome")
	wantConsoleFrame(t, c, websocket.BinaryMessage, "")
	if err := c.WriteMessage(websocket.TextMessage, []byte("fixture")); err != nil {
		t.Fatal(err)
	}
	wantConsoleFrame(t, c, websocket.TextMessage, "line one\n")
	wantConsoleFrame(t, c, websocket.BinaryMessage, "\x01turn notice\n")
	wantConsoleFrame(t, c, websocket.TextMessage, "line two\n")
	wantConsoleFrame(t, c, websocket.BinaryMessage, "")
}

func TestConsoleTicketLoginOrigin(t *testing.T) {
	f := newConsoleFixture(t)
	for _, origins := range [][]string{nil, {"https://other.test"}, {f.http.URL, f.http.URL}} {
		if w := f.login(t, "0", origins...); w.Code != 403 || w.Body.String() != "same origin required\n" {
			t.Fatal("ticket issuer did not enforce exact Origin")
		}
	}
	if w := f.login(t, "0", f.http.URL); w.Code != 200 || !strings.Contains(w.Body.String(), `"command_ticket"`) {
		t.Fatal("valid origin did not reach issuer")
	}
}

func TestLoopbackBrowserNumericHost(t *testing.T) {
	const host = "127.0.0.1:8123"
	f := newConsoleFixture(t)
	h := f.server.loopbackBrowser(host)
	for _, tc := range []struct {
		host string
		want int
	}{{host, 200}, {"localhost:8123", 404}, {"127.0.0.1:8124", 404}} {
		r := httptest.NewRequest("POST", "http://"+tc.host+"/auth/login", strings.NewReader(`{"race":"Testers","governor":0,"password":"pw"}`))
		r.Header.Set("Origin", "http://"+host)
		r.Header.Set("X-GB-Console", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want || strings.Contains(w.Body.String(), `"command_ticket"`) != (tc.want == 200) {
			t.Fatalf("host %s status %d", tc.host, w.Code)
		}
	}
}

func TestConsoleCapacityAndDraining(t *testing.T) {
	f := newConsoleFixture(t)
	refused := func(body string) {
		t.Helper()
		c, r, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(f.http.URL, "http")+consolePath, http.Header{"Origin": {f.http.URL}})
		if c != nil {
			_ = c.Close()
		}
		if err == nil || r == nil {
			t.Fatal("expected HTTP refusal before upgrade")
		}
		defer func() { _ = r.Body.Close() }()
		got, err := io.ReadAll(r.Body)
		if err != nil || r.StatusCode != 503 || string(got) != body+"\n" {
			t.Fatalf("unexpected refusal %d %q", r.StatusCode, got)
		}
	}
	f.server.draining.Store(true)
	refused("server shutting down")
	f.server.draining.Store(false)
	for range 8 {
		c := f.socket(t, "0")
		wantConsoleFrame(t, c, websocket.TextMessage, "welcome")
	}
	refused("console busy")
	if f.server.Registry().Count() != 8 || f.game.validations.Load() != 8 {
		t.Fatal("unexpected admitted count")
	}
}

func TestFullConsolePoolPreservesReadLogin(t *testing.T) {
	f := newConsoleFixture(t)
	for range 128 {
		w := f.login(t, "0", f.http.URL)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"command_ticket"`) || w.Header().Get("X-GB-Console-Status") != "" {
			t.Fatal("pool filled early")
		}
	}
	w := f.login(t, "0", f.http.URL)
	var data struct {
		Token  string
		Ticket string `json:"command_ticket"`
	}
	if w.Code != 200 || w.Header().Get("X-GB-Console-Status") != "busy" || json.Unmarshal(w.Body.Bytes(), &data) != nil || data.Token == "" || data.Ticket != "" {
		t.Fatal("expected read login and retryable capacity status")
	}
	r := httptest.NewRequest("GET", f.http.URL+"/api/v1/me/home-system", nil)
	r.Header.Set("Authorization", "Bearer "+data.Token)
	read := httptest.NewRecorder()
	f.http.Config.Handler.ServeHTTP(read, r)
	if read.Code != 503 {
		t.Fatalf("read credential did not reach the unavailable fixture actor: %d", read.Code)
	}
}

func TestPlayerNoticeAndRepliesRemainText(t *testing.T) {
	f := newConsoleFixture(t)
	player := httptest.NewServer(f.server.Handler())
	defer player.Close()
	status, token := login(t, player.URL, "Testers", "pw")
	if status != 200 {
		t.Fatal("fixture login refused")
	}
	c, r, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(player.URL, "http")+"/ws", http.Header{"Authorization": {"Bearer " + token}})
	if r != nil {
		_ = r.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	wantConsoleFrame(t, c, websocket.TextMessage, "welcome")
	// Two commands witness that no browser completion frames follow either
	// the welcome or the first command on the ordinary player socket.
	for range 2 {
		if err := c.WriteMessage(websocket.TextMessage, []byte("fixture")); err != nil {
			t.Fatal(err)
		}
		for _, text := range []string{"line one\n", "turn notice\n", "line two\n"} {
			wantConsoleFrame(t, c, websocket.TextMessage, text)
		}
	}
}
