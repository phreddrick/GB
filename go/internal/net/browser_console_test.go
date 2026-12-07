package net

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestConsoleTicketLifetime(t *testing.T) {
	pool := consoleTickets{pending: make(map[string]consoleTicket)}
	now := time.Now()
	id := Identity{PlayerNum: 2, Governor: 1, Revision: strings.Repeat("a", 64), ExpiresAt: now.Add(time.Hour).Unix()}
	key := pool.issue(id, now)
	actual, ok := pool.consume(key, now)
	if !ok || actual != id {
		t.Fatal("ticket lost server-derived governor identity")
	}
	if _, ok := pool.consume(key, now); ok {
		t.Fatal("ticket replayed")
	}
	if _, ok := pool.consume(pool.issue(id, now), now.Add(30*time.Second)); ok {
		t.Fatal("expired ticket accepted")
	}
	id.God = true
	if pool.issue(id, now) != "" {
		t.Fatal("issued privileged ticket")
	}
	id.God = false
	for range 128 {
		if pool.issue(id, now) == "" {
			t.Fatal("ticket pool filled early")
		}
	}
	if pool.issue(id, now) != "" || pool.issue(id, now.Add(time.Minute)) == "" {
		t.Fatal("ticket pool bound or reclamation failed")
	}
}

func TestConsoleAdmission(t *testing.T) {
	game := newFakeEngine()
	game.echo = true
	srv, player := newTestServer(t, game, map[string]string{"GB_ADDR": "0.0.0.0:8080"})
	const host = "browser.test"
	browser := DevBrowser{host: host, clients: netip.MustParsePrefix("10.1.2.3/32")}
	private := httptest.NewServer(browser.HTTP(srv).Handler)
	defer private.Close()
	headers := http.Header{"Host": {host}, "Origin": {"https://" + host}, "X-Real-Ip": {"10.1.2.3"}, "X-Forwarded-Proto": {"https"}}
	login := func(governor int) (string, string) {
		r := httptest.NewRequest("POST", "https://"+host+"/auth/login", strings.NewReader(fmt.Sprintf(`{"race":"Testers","governor":%d,"password":"pw"}`, governor)))
		r.Header = headers.Clone()
		r.Header.Set("X-GB-Console", "1")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		private.Config.Handler.ServeHTTP(w, r)
		var data struct {
			Token  string
			Ticket string `json:"command_ticket"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil || data.Token == "" || data.Ticket == "" {
			t.Fatal("expected independent read token and ticket")
		}
		return data.Token, data.Ticket
	}
	read, ticket := login(0)
	for _, token := range []string{read, ticket} {
		r := httptest.NewRequest("GET", "/ws", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		player.Config.Handler.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatal("browser credential accepted by player socket")
		}
	}
	for _, path := range []string{consolePath, "/api/browser" + consolePath} {
		w := httptest.NewRecorder()
		player.Config.Handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 404 {
			t.Fatal("public listener registered browser console")
		}
	}
	wsURL := "ws" + strings.TrimPrefix(private.URL, "http") + consolePath
	for _, h := range []string{"Origin", "Host", "X-Real-Ip", "X-Forwarded-Proto"} {
		wrong := headers.Clone()
		wrong.Del(h)
		conn, response, err := websocket.DefaultDialer.Dial(wsURL, wrong)
		if conn != nil {
			_ = conn.Close()
		}
		if err == nil || response == nil || response.StatusCode != 403 {
			t.Fatalf("missing %s passed private fence", h)
		}
		_ = response.Body.Close()
	}
	connect := func(value string) *websocket.Conn {
		c, response, err := websocket.DefaultDialer.Dial(wsURL, headers)
		if response != nil {
			_ = response.Body.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
		if err := c.WriteMessage(websocket.TextMessage, []byte(value)); err != nil {
			t.Fatal(err)
		}
		return c
	}
	reject := func(value string) {
		c := connect(value)
		if _, _, err := c.ReadMessage(); err == nil {
			t.Fatal("unauthorized first frame reached player session")
		}
	}
	reject(read)
	reject("who")
	// The fixture can sign in governor 1 but only governor 0 is still
	// current at socket admission. Issuance alone must not dispatch.
	_, stale := login(1)
	reject(stale)
	if srv.registry.Count() != 0 {
		t.Fatal("invalid identity registered")
	}
	c := connect(ticket)
	frame := func(kind int, text string) {
		k, data, err := c.ReadMessage()
		if err != nil || k != kind || string(data) != text {
			t.Fatal("unexpected console framing or text", err)
		}
	}
	frame(websocket.TextMessage, "Welcome back, Testers.\n")
	frame(websocket.BinaryMessage, "")
	reject(ticket)
	if err := c.WriteMessage(websocket.TextMessage, []byte("\u0085")); err != nil {
		t.Fatal(err)
	}
	frame(websocket.BinaryMessage, "")
	if err := c.WriteMessage(websocket.TextMessage, []byte("who")); err != nil {
		t.Fatal(err)
	}
	frame(websocket.TextMessage, "echo: who\n")
	frame(websocket.BinaryMessage, "")
	srv.registry.RevalidateSessions(func(Identity) bool { return false })
	if _, _, err := c.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseGoingAway) {
		t.Fatal("revoked session was not closed", err)
	}
}
