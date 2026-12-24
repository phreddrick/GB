package net

import (
	"context"
	"crypto/rand"
	"errors"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/phreddrick/GB/go/internal/browseraccount"
	"github.com/phreddrick/GB/go/internal/enrollmentapi"
	"github.com/phreddrick/GB/go/internal/wirejson"
	"golang.org/x/oauth2"
)

const oidcCallback = "/auth/oidc/callback"
const flowCookie = "__Host-gb-oidc"
const finishCookie = "__Host-gb-oidc-finish"

// Only the fenced private listener supplies this value after validating its proxy headers.
type oidcClientKey struct{}

const (
	oidcAttemptWindow = time.Minute
	oidcClientLimit   = 10
	oidcProcessLimit  = 48
)

type oidcAttempt struct {
	client netip.Addr
	at     time.Time
}

type oidcFlow struct {
	Mode, Username, Account, Binder, Nonce, Verifier string
	Target                                           *browseraccount.Target
	Expires                                          time.Time
}
type oidcResult struct {
	Identity browseraccount.External
	Receipt  string
	Expires  time.Time
}
type BrowserOIDC struct {
	issuer, origin string
	client         *http.Client
	config         oauth2.Config
	verifier       *oidc.IDTokenVerifier
	mu             sync.Mutex
	attempts       []oidcAttempt
	pending        map[string]oidcFlow
	results        map[string]oidcResult
}

func secureEndpoint(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == "" && u.RawQuery == ""
}

// The protected settings name a single issuer. Discovery, token and key
// requests have a deadline and cannot follow HTTP redirects.
func NewBrowserOIDC(ctx context.Context, raw []byte, host string) (*BrowserOIDC, error) {
	var s struct {
		Issuer   string `json:"issuer"`
		ClientID string `json:"client_id"`
		Secret   string `json:"client_secret"`
		Redirect string `json:"redirect_uri"`
	}
	invalid := errors.New("invalid private browser OIDC configuration or provider")
	origin := "https://" + host
	if wirejson.Decode(raw, &s) != nil || !secureEndpoint(s.Issuer) || s.ClientID == "" || s.Secret == "" || s.Redirect != origin+oidcCallback {
		return nil, invalid
	}
	c := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	ctx = oidc.ClientContext(ctx, c)
	p, e := oidc.NewProvider(ctx, s.Issuer)
	if e != nil {
		return nil, invalid
	}
	ep := p.Endpoint()
	var meta struct {
		Keys string `json:"jwks_uri"`
	}
	if p.Claims(&meta) != nil || !secureEndpoint(meta.Keys) || !secureEndpoint(ep.AuthURL) || !secureEndpoint(ep.TokenURL) {
		return nil, invalid
	}
	// Host-only cookies are shared across ports. The user's provider must
	// never receive the private browser's state or redemption cookies.
	appURL, _ := url.Parse(origin)
	for _, endpoint := range []string{s.Issuer, ep.AuthURL} {
		u, _ := url.Parse(endpoint)
		if strings.EqualFold(strings.TrimSuffix(u.Hostname(), "."), strings.TrimSuffix(appURL.Hostname(), ".")) {
			return nil, invalid
		}
	}
	// Use only one client authentication method; never replay a token exchange
	// with a different method after an ambiguous response.
	ep.AuthStyle = oauth2.AuthStyleInHeader
	return &BrowserOIDC{issuer: s.Issuer, origin: origin, client: c, config: oauth2.Config{ClientID: s.ClientID, ClientSecret: s.Secret, RedirectURL: s.Redirect, Endpoint: ep, Scopes: []string{oidc.ScopeOpenID}}, verifier: p.Verifier(&oidc.Config{ClientID: s.ClientID, SupportedSigningAlgs: []string{oidc.RS256, oidc.ES256}}), pending: make(map[string]oidcFlow), results: make(map[string]oidcResult)}, nil
}
func setFlowCookie(w http.ResponseWriter, name, value string, seconds int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: seconds})
}
func cookieValue(r *http.Request, name string) string {
	cookies := r.CookiesNamed(name)
	if len(cookies) != 1 {
		return ""
	}
	return cookies[0].Value
}
func (o *BrowserOIDC) start(f oidcFlow) (string, string, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	now := time.Now()
	for k, v := range o.pending {
		if !now.Before(v.Expires) {
			delete(o.pending, k)
		}
	}
	for k, v := range o.results {
		if !now.Before(v.Expires) {
			delete(o.results, k)
		}
	}
	if len(o.pending)+len(o.results) >= 128 {
		return "", "", false
	}
	f.Binder = rand.Text()
	f.Nonce = rand.Text()
	f.Verifier = oauth2.GenerateVerifier()
	f.Expires = now.Add(5 * time.Minute)
	state := rand.Text()
	o.pending[state] = f
	opts := []oauth2.AuthCodeOption{oidc.Nonce(f.Nonce), oauth2.S256ChallengeOption(f.Verifier)}
	if f.Mode == "link" {
		opts = append(opts, oauth2.SetAuthURLParam("prompt", "login"))
	}
	return o.config.AuthCodeURL(state, opts...), f.Binder, true
}
func (o *BrowserOIDC) take(r *http.Request) (oidcFlow, string, bool) {
	var empty oidcFlow
	if len(r.URL.RawQuery) > 4096 {
		return empty, "", false
	}
	q, e := url.ParseQuery(r.URL.RawQuery)
	if e != nil || q.Get("state") == "" || q.Get("code") == "" || (q.Has("iss") && q.Get("iss") != o.issuer) {
		return empty, "", false
	}
	for key, v := range q {
		if len(v) != 1 || (key != "state" && key != "code" && key != "iss" && key != "session_state") {
			return empty, "", false
		}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	f, ok := o.pending[q.Get("state")]
	if !ok || f.Binder != cookieValue(r, flowCookie) || !time.Now().Before(f.Expires) {
		return empty, "", false
	}
	delete(o.pending, q.Get("state"))
	return f, q.Get("code"), true
}
func (o *BrowserOIDC) identity(ctx context.Context, code string, f oidcFlow) (browseraccount.External, error) {
	var x browseraccount.External
	ctx = oidc.ClientContext(ctx, o.client)
	token, e := o.config.Exchange(ctx, code, oauth2.VerifierOption(f.Verifier))
	if e != nil {
		return x, errors.New("provider exchange refused")
	}
	raw, _ := token.Extra("id_token").(string)
	id, e := o.verifier.Verify(ctx, raw)
	if e != nil || id.Issuer != o.issuer || id.Nonce != f.Nonce || id.Subject == "" || len(id.Subject) > 255 || strings.ContainsAny(id.Subject, "\r\n\x00") {
		return x, errors.New("invalid provider identity")
	}
	var claims struct {
		Party string `json:"azp"`
	}
	if id.Claims(&claims) != nil || (claims.Party != "" || len(id.Audience) > 1) && claims.Party != o.config.ClientID {
		return x, errors.New("invalid authorized party")
	}
	return browseraccount.External{Issuer: id.Issuer, Subject: id.Subject}, nil
}

// Recheck at both credential-bearing POST boundaries, independent of listener middleware.
func (o *BrowserOIDC) allowJSONPost(w http.ResponseWriter, r *http.Request) bool {
	origins := r.Header.Values("Origin")
	if o.origin == "" || len(origins) != 1 || origins[0] != o.origin {
		http.Error(w, "same origin required", http.StatusForbidden)
		return false
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if len(r.Header.Values("Content-Type")) != 1 || err != nil || media != "application/json" {
		http.Error(w, "expected JSON", http.StatusUnsupportedMediaType)
		return false
	}
	return true
}

// Keep only admitted starts in one bounded rolling window. A refusal does not
// prolong the window. Direct callers share the zero-address budget.
func (o *BrowserOIDC) allowAttempt(client netip.Addr, now time.Time) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	cutoff := now.Add(-oidcAttemptWindow)
	recent := o.attempts[:0]
	count := 0
	for _, a := range o.attempts {
		if a.at.After(cutoff) {
			recent = append(recent, a)
			if a.client == client {
				count++
			}
		}
	}
	o.attempts = recent
	if count >= oidcClientLimit || len(recent) >= oidcProcessLimit {
		return false
	}
	o.attempts = append(recent, oidcAttempt{client: client, at: now})
	return true
}

func (o *BrowserOIDC) register(mux *http.ServeMux, srv *Server, issue func(http.ResponseWriter, *http.Request, string, bool, string, *browseraccount.External)) {
	db := srv.browserAccounts.Store()
	mux.HandleFunc("GET /auth/oidc/options", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"supported": true})
	})
	mux.HandleFunc("POST /auth/oidc/start", func(w http.ResponseWriter, r *http.Request) {
		if !o.allowJSONPost(w, r) {
			return
		}
		var in struct {
			Mode     string                 `json:"mode"`
			Username string                 `json:"username,omitempty"`
			Password string                 `json:"password,omitempty"`
			Target   *browseraccount.Target `json:"target,omitempty"`
		}
		if enrollmentapi.DecodeBody(r.Body, &in) != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		f := oidcFlow{Mode: in.Mode, Username: in.Username, Target: in.Target}
		switch in.Mode {
		case "login":
			if in.Username != "" || in.Password != "" || in.Target != nil {
				http.Error(w, "invalid request", http.StatusBadRequest)
				return
			}
		case "request":
			if !enrollmentapi.ID(in.Username, 64) || in.Password != "" || in.Target == nil || !in.Target.Valid() || in.Target.Intent != "account" && in.Target.GameID != srv.game.Status().Universe.GameID() {
				http.Error(w, "invalid request", http.StatusBadRequest)
				return
			}
		case "link":
			if in.Target != nil || !enrollmentapi.ID(in.Username, 64) || in.Password == "" || len(in.Password) > 72 {
				http.Error(w, "invalid request", http.StatusBadRequest)
				return
			}
		default:
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		client, _ := r.Context().Value(oidcClientKey{}).(netip.Addr)
		if !o.allowAttempt(client, time.Now()) {
			w.Header().Set("Retry-After", strconv.Itoa(int(oidcAttemptWindow/time.Second)))
			http.Error(w, "too many sign-in attempts; try again later", http.StatusTooManyRequests)
			return
		}
		if f.Mode == "link" {
			select {
			case srv.accountChecks <- struct{}{}:
				defer func() { <-srv.accountChecks }()
			default:
				http.Error(w, "busy", http.StatusServiceUnavailable)
				return
			}
			f.Account, _ = srv.browserAccounts.Verify(in.Username, in.Password)
			if f.Account == "" {
				http.Error(w, "sign-in refused", http.StatusUnauthorized)
				return
			}
		}
		if f.Mode == "request" && !srv.allowAccountRequest(time.Now()) {
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		dest, binder, ok := o.start(f)
		if !ok {
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		setFlowCookie(w, flowCookie, binder, 300)
		writeJSON(w, 200, map[string]string{"url": dest})
	})
	mux.HandleFunc("GET "+oidcCallback, func(w http.ResponseWriter, r *http.Request) {
		f, code, ok := o.take(r)
		if !ok {
			http.Error(w, "sign-in refused", http.StatusUnauthorized)
			return
		}
		setFlowCookie(w, flowCookie, "", -1)
		x, e := o.identity(r.Context(), code, f)
		if e != nil {
			http.Error(w, "sign-in refused", http.StatusUnauthorized)
			return
		}
		result := oidcResult{Identity: x, Expires: time.Now().Add(time.Minute)}
		switch f.Mode {
		case "request":
			if f.Target.Intent != "account" && f.Target.GameID != srv.game.Status().Universe.GameID() {
				http.Error(w, "game changed", http.StatusConflict)
				return
			}
			select {
			case srv.accountChecks <- struct{}{}:
				defer func() { <-srv.accountChecks }()
			default:
				http.Error(w, "busy", http.StatusServiceUnavailable)
				return
			}
			result.Receipt, e = db.SubmitExternal(f.Username, *f.Target, x)
		case "link":
			e = db.LinkAuthenticated(f.Account, x)
		}
		if e != nil {
			http.Error(w, "identity request refused", http.StatusConflict)
			return
		}
		key := rand.Text()
		o.mu.Lock()
		o.results[key] = result
		o.mu.Unlock()
		setFlowCookie(w, finishCookie, key, 60)
		http.Redirect(w, r, "/game/home/#oidc", http.StatusSeeOther)
	})
	mux.HandleFunc("POST /auth/oidc/finish", func(w http.ResponseWriter, r *http.Request) {
		if !o.allowJSONPost(w, r) {
			return
		}
		key := cookieValue(r, finishCookie)
		setFlowCookie(w, finishCookie, "", -1)
		o.mu.Lock()
		v, ok := o.results[key]
		delete(o.results, key)
		o.mu.Unlock()
		if !ok || !time.Now().Before(v.Expires) {
			http.Error(w, "sign-in refused", http.StatusUnauthorized)
			return
		}
		if v.Receipt != "" {
			writeJSON(w, 200, map[string]string{"receipt": v.Receipt})
			return
		}
		id, member := db.ExternalAccount(v.Identity)
		if id == "" {
			http.Error(w, "sign-in refused", http.StatusUnauthorized)
			return
		}
		generation, err := db.ApproverGeneration(id, v.Identity)
		if err != nil {
			http.Error(w, "accounts unavailable", http.StatusServiceUnavailable)
			return
		}
		issue(w, r, id, member, generation, &v.Identity)
	})
}
