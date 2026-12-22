package net

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

func TestOIDCFlowBoundaries(t *testing.T) {
	o := BrowserOIDC{config: oauth2.Config{Endpoint: oauth2.Endpoint{AuthURL: "https://issuer.invalid/authorize"}}, pending: map[string]oidcFlow{}, results: map[string]oidcResult{}}
	begin := func() (*http.Request, string) {
		loc, cookie, ok := o.start(oidcFlow{Mode: "login"})
		if !ok {
			t.Fatal("flow refused")
		}
		u, e := url.Parse(loc)
		if e != nil {
			t.Fatal(e)
		}
		q := u.Query()
		if q.Get("nonce") == "" || q.Get("code_challenge_method") != "S256" {
			t.Fatal("missing proof binding")
		}
		return httptest.NewRequest(http.MethodGet, oidcCallback+"?code=fixture&state="+q.Get("state"), nil), cookie
	}
	r, key := begin()
	if _, _, ok := o.take(r); ok {
		t.Fatal("missing cookie accepted")
	}
	r.Header.Set("Cookie", flowCookie+"="+key)
	if _, _, ok := o.take(r); !ok {
		t.Fatal("correct binding refused")
	}
	if _, _, ok := o.take(r); ok {
		t.Fatal("callback replay accepted")
	}
	r, key = begin()
	r.Header.Set("Cookie", flowCookie+"="+key)
	state := r.URL.Query().Get("state")
	f := o.pending[state]
	f.Expires = time.Now().Add(-time.Minute)
	o.pending[state] = f
	if _, _, ok := o.take(r); ok {
		t.Fatal("expired flow accepted")
	}
	if _, e := NewBrowserOIDC(context.Background(), []byte(`{"issuer":"http://invalid","client_id":"fixture","client_secret":"fixture","redirect_uri":"https://private.invalid/auth/oidc/callback"}`), "private.invalid"); e == nil {
		t.Fatal("insecure issuer accepted")
	}
}
