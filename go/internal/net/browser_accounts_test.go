package net

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/phreddrick/GB/go/internal/browseraccount"
	"golang.org/x/crypto/bcrypt"
)

func TestBrowserAccountSessionBoundaries(t *testing.T) {
	h, err := bcrypt.GenerateFromPassword([]byte("a fixture password"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{"version": 1, "accounts": []browseraccount.Account{{ID: "independent", Username: "observer", Verifier: string(h), Memberships: []browseraccount.Membership{}}}})
	if err != nil {
		t.Fatal(err)
	}
	d, err := browseraccount.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	srv := New(testCfg(t, nil), newFakeEngine(), Options{BrowserAccounts: d})
	const origin = "https://fixture.example"
	listener := func() *http.ServeMux {
		m := http.NewServeMux()
		srv.registerBrowserGame(m, origin, "fixture")
		return m
	}
	browser := listener()
	request := func(handler http.Handler, method, path, body, from, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		if from != "" {
			r.Header.Set("Origin", from)
		}
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	const valid = `{"username":"observer","password":"a fixture password"}`
	if w := request(browser, "GET", browseraccount.OptionsPath, "", "", ""); strings.TrimSpace(w.Body.String()) != `{"account_login":true}` {
		t.Fatal("unexpected pre-authentication discovery")
	}
	for _, test := range []struct {
		body, from string
		status     int
	}{
		{valid, "", 403}, {valid, "https://elsewhere.example", 403}, {`{"username":"observer","password":"a fixture password","governor":0}`, origin, 400},
		{`{"username":"observer","password":"wrong"}`, origin, 401}, {`{"username":"unknown","password":"wrong"}`, origin, 401},
	} {
		w := request(browser, "POST", browseraccount.LoginPath, test.body, test.from, "")
		if w.Code != test.status {
			t.Errorf("expected %d; got %d", test.status, w.Code)
		}
	}
	login := request(browser, "POST", browseraccount.LoginPath, valid, origin, "")
	var session struct {
		AccountToken string      `json:"account_token"`
		Game         *loginGrant `json:"game"`
	}
	if login.Code != 200 || json.Unmarshal(login.Body.Bytes(), &session) != nil || session.AccountToken == "" || session.Game != nil {
		t.Fatal("unexpected independent-account grant")
	}
	if w := request(browser, "GET", browseraccount.SelfPath, "", "", session.AccountToken); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"account_id":"independent"}` {
		t.Fatal("self refused")
	}
	if w := request(listener(), "GET", browseraccount.SelfPath, "", "", session.AccountToken); w.Code != 401 {
		t.Fatal("account token crossed listener lifetime")
	}
	if w := request(browser, "GET", "/api/v1/me/home-system", "", "", session.AccountToken); w.Code != 401 {
		t.Fatal("account token granted game access")
	}
	for _, p := range []string{browseraccount.LoginPath, browseraccount.OptionsPath, browseraccount.SelfPath} {
		if w := request(srv.Handler(), "POST", p, valid, origin, ""); w.Code != 404 {
			t.Fatal("account endpoint on public listener", p)
		}
	}
	if w := request(srv.Handler(), "POST", "/auth/login", valid, origin, ""); w.Code != 400 {
		t.Fatal("public player accepted browser account schema")
	}
}
