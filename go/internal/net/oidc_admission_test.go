package net

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/browseraccount"
)

const admissionHost = "gb.example.test"
const admissionOrigin = "https://" + admissionHost

func admissionFixture(t *testing.T, private bool) (*BrowserOIDC, *Server, http.Handler) {
	t.Helper()
	o := &BrowserOIDC{origin: admissionOrigin, pending: make(map[string]oidcFlow), results: make(map[string]oidcResult)}
	srv := New(testCfg(t, nil), newFakeEngine(), Options{BrowserAccounts: &browseraccount.Directory{}, OIDC: o})
	if private {
		b := DevBrowser{host: admissionHost, clients: netip.MustParsePrefix("10.0.0.0/24")}
		return o, srv, b.HTTP(srv).Handler
	}
	mux := http.NewServeMux()
	o.register(mux, srv, nil)
	return o, srv, mux
}

func admissionRequest(h http.Handler, path, ip string, body io.Reader, origins, media []string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, admissionOrigin+"/auth/oidc/"+path, body)
	r.Header.Set("X-Real-IP", ip)
	r.Header.Set("X-Forwarded-Proto", "https")
	for _, v := range origins {
		r.Header.Add("Origin", v)
	}
	for _, v := range media {
		r.Header.Add("Content-Type", v)
	}
	r.Header.Set("Cookie", finishCookie+"=fixture-ticket")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

type unreadOIDCBody struct{ t *testing.T }

func (b unreadOIDCBody) Read([]byte) (int, error) {
	b.t.Fatal("read a body before admitting the POST")
	return 0, io.EOF
}

func TestOIDCPostAdmission(t *testing.T) {
	origin := []string{admissionOrigin}
	media := []string{"application/json; charset=utf-8"}
	for _, private := range []bool{false, true} {
		t.Run(fmt.Sprintf("private_listener_%t", private), func(t *testing.T) {
			o, _, h := admissionFixture(t, private)
			o.results["fixture-ticket"] = oidcResult{Receipt: "accepted", Expires: time.Now().Add(time.Minute)}
			for _, path := range []string{"start", "finish"} {
				for _, tc := range []struct {
					name           string
					origins, types []string
					status         int
				}{
					{"missing_origin", nil, media, 403},
					{"different_origin", []string{"https://other.example"}, media, 403},
					{"duplicate_origin", []string{admissionOrigin, admissionOrigin}, media, 403},
					{"combined_origin", []string{admissionOrigin + ", " + admissionOrigin}, media, 403},
					{"missing_type", origin, nil, 415},
					{"wrong_type", origin, []string{"text/plain"}, 415},
					{"malformed_type", origin, []string{"application/json; charset="}, 415},
					{"ambiguous_type", origin, []string{"application/json", "text/plain"}, 415},
				} {
					t.Run(path+"/"+tc.name, func(t *testing.T) {
						w := admissionRequest(h, path, "10.0.0.1", unreadOIDCBody{t}, tc.origins, tc.types)
						if w.Code != tc.status || len(w.Header().Values("Set-Cookie")) != 0 || len(o.attempts) != 0 || len(o.pending) != 0 || len(o.results) != 1 {
							t.Fatalf("HTTP %d, admissions %d, flows %d, receipts %d", w.Code, len(o.attempts), len(o.pending), len(o.results))
						}
					})
				}
			}
			start := admissionRequest(h, "start", "10.0.0.1", strings.NewReader(`{"mode":"login"}`), origin, media)
			if start.Code != 200 || len(start.Result().Cookies()) != 1 || start.Result().Cookies()[0].Name != flowCookie || len(o.pending) != 1 {
				t.Fatal("valid start refused")
			}
			redeem := func() *httptest.ResponseRecorder {
				return admissionRequest(h, "finish", "10.0.0.1", strings.NewReader("{}"), origin, media)
			}
			if w := redeem(); w.Code != 200 || !strings.Contains(w.Body.String(), "accepted") {
				t.Fatal("original finish ticket lost")
			}
			if w := redeem(); w.Code != 401 {
				t.Fatal("finish replay accepted")
			}
		})
	}
}

func TestOIDCStartBudgets(t *testing.T) {
	const login = `{"mode":"login"}`
	const link = `{"mode":"link","username":"fixture","password":"unused"}`
	const request = `{"mode":"request","username":"fixture","target":{"intent":"account"}}`
	for _, private := range []bool{false, true} {
		t.Run(fmt.Sprintf("private_listener_%t", private), func(t *testing.T) {
			o, srv, h := admissionFixture(t, private)
			start := func(ip, body string) *httptest.ResponseRecorder {
				return admissionRequest(h, "start", ip, strings.NewReader(body), []string{admissionOrigin}, []string{"application/json"})
			}
			ip := "10.0.0.1"
			if w := start(ip, link); w.Code != 401 {
				t.Fatalf("bad link password: HTTP %d", w.Code)
			}
			for i := 1; i < oidcClientLimit; i++ {
				if w := start(ip, login); w.Code != 200 {
					t.Fatalf("login %d: HTTP %d", i, w.Code)
				}
			}
			// An admitted link would hit the busy password-check semaphore.
			for i := 0; i < cap(srv.accountChecks); i++ {
				srv.accountChecks <- struct{}{}
			}
			for _, body := range []string{link, login, request} {
				w := start(ip, body)
				if w.Code != 429 || w.Header().Get("Retry-After") != "60" || w.Header().Get("Set-Cookie") != "" || len(o.pending) != oidcClientLimit-1 {
					t.Fatalf("throttle: HTTP %d, flows %d", w.Code, len(o.pending))
				}
			}
			// A client at the start limit can still finish an already authorized request.
			o.results["fixture-ticket"] = oidcResult{Receipt: "accepted", Expires: time.Now().Add(time.Minute)}
			finish := admissionRequest(h, "finish", ip, strings.NewReader("{}"), []string{admissionOrigin}, []string{"application/json"})
			if finish.Code != 200 || !strings.Contains(finish.Body.String(), "accepted") {
				t.Fatalf("finish while start budget exhausted: HTTP %d", finish.Code)
			}
			w := start("10.0.0.2", login)
			if private && w.Code != 200 || !private && w.Code != 429 {
				t.Fatalf("second address: HTTP %d", w.Code)
			}
			// Move the admitted timestamps beyond the window without sleeping.
			for i := range o.attempts {
				o.attempts[i].at = o.attempts[i].at.Add(-oidcAttemptWindow)
			}
			if w := start(ip, login); w.Code != 200 {
				t.Fatalf("subsequent login: HTTP %d", w.Code)
			}
			for i := 0; i < 12; i++ {
				if !srv.allowAccountRequest(time.Now()) {
					t.Fatal("unexpected intake charge")
				}
			}
			before := len(o.pending)
			if w := start(ip, request); w.Code != 503 || len(o.pending) != before {
				t.Fatalf("account intake gate: HTTP %d", w.Code)
			}
		})
	}
}

func TestOIDCRollingBudget(t *testing.T) {
	var o BrowserOIDC
	a := netip.MustParseAddr("10.0.0.1")
	now := time.Now()
	for i := 0; i < oidcClientLimit; i++ {
		if !o.allowAttempt(a, now.Add(time.Duration(i)*time.Second)) {
			t.Fatal("early refusal")
		}
	}
	if o.allowAttempt(a, now.Add(oidcAttemptWindow-time.Nanosecond)) || !o.allowAttempt(a, now.Add(oidcAttemptWindow)) || o.allowAttempt(a, now.Add(oidcAttemptWindow)) {
		t.Fatal("rolling window did not release exactly one slot")
	}
	now = now.Add(2 * oidcAttemptWindow)
	var wg sync.WaitGroup
	var admitted atomic.Int32
	for i := byte(0); i < 200; i++ {
		wg.Go(func() {
			ip := netip.AddrFrom4([4]byte{10, 0, 1, i})
			if o.allowAttempt(ip, now) {
				admitted.Add(1)
			}
		})
	}
	wg.Wait()
	if admitted.Load() != oidcProcessLimit || len(o.attempts) != oidcProcessLimit {
		t.Fatalf("global admissions %d; retained %d", admitted.Load(), len(o.attempts))
	}
	if !o.allowAttempt(a, now.Add(oidcAttemptWindow)) || len(o.attempts) != 1 {
		t.Fatal("global budget did not recover")
	}
}
