package net

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/browseraccount"
)

type reviewerFixture struct{ *fakeEngine }

func (reviewerFixture) ReviewMembership(context.Context, browseraccount.Target) (*browseraccount.Membership, error) {
	panic("unexpected review")
}
func (reviewerFixture) DecideRegistration(context.Context, browseraccount.RegistrationDecision) (browseraccount.Design, error) {
	panic("unexpected decision")
}

func TestApproverSessionBoundaries(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	db, e := browseraccount.OpenStore(filepath.Join(dir, "accounts.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = db.Close() }()
	world := "universe-" + strings.Repeat("a", 64)
	member := browseraccount.Membership{GameID: world, Player: 2, Race: "Fixture", Governor: 0, GovernorName: "Governor", CredentialRevision: strings.Repeat("a", 64)}
	mapped := browseraccount.Target{Intent: "link", GameID: world, Player: 2, Race: "Fixture", Governor: 0}
	approver := browseraccount.Target{Intent: "account"}
	const password = "fixture-only-password"
	identity := func(name string) browseraccount.External {
		return browseraccount.External{Issuer: "https://provider.invalid", Subject: "opaque-" + name}
	}
	for _, name := range []string{"player", "reviewer"} {
		target := approver
		var binding *browseraccount.Membership
		if name == "player" {
			target = mapped
			binding = &member
		}
		id, e := db.Submit(name, password, target)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = db.Decide(browseraccount.Decision{ID: id, Username: name, Target: target, Binding: binding, Action: "approve"}, binding); e != nil {
			t.Fatal(e)
		}
		if e = db.LinkAuthenticated(id, identity(name)); e != nil {
			t.Fatal(e)
		}
		grantErr := db.SetApprover(browseraccount.ApproverChange{Account: id, External: identity(name), Enabled: true})
		if (grantErr == nil) != (name == "reviewer") {
			t.Fatal("unexpected grant eligibility")
		}
	}
	o := &BrowserOIDC{origin: admissionOrigin, results: map[string]oidcResult{}}
	srv := New(testCfg(t, nil), reviewerFixture{newFakeEngine()}, Options{BrowserAccounts: db.Directory(), OIDC: o})
	h := http.NewServeMux()
	srv.registerAccounts(h, admissionOrigin, make([]byte, 32), nil)
	post := func(path, body, token, origin, media string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("Cookie", finishCookie+"=fixture")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if media != "" {
			r.Header.Set("Content-Type", media)
		}
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, name := range []string{"player", "reviewer"} {
		for _, mode := range []string{"password", "provider"} {
			path, body := "/auth/account", `{"username":"`+name+`","password":"`+password+`"}`
			if mode == "provider" {
				path, body = "/auth/oidc/finish", "{}"
				o.results["fixture"] = oidcResult{Identity: identity(name), Expires: time.Now().Add(time.Minute)}
			}
			w := post(path, body, "", admissionOrigin, "application/json")
			var reply struct {
				Token string `json:"account_token"`
			}
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.Token == "" {
				t.Fatal("fixture login", w.Code)
			}
			privileged := mode == "provider" && name == "reviewer"
			for _, route := range []string{"accounts", "designs", "preview", "decide", "design-decision"} {
				status := post(reviewPath+route, `{"after":""}`, reply.Token, admissionOrigin, "application/json").Code
				want := 403
				if privileged {
					want = 409
					if route == "accounts" || route == "designs" {
						want = 200
					}
				}
				if status != want {
					t.Fatalf("%s/%s %s got %d want %d", name, mode, route, status, want)
				}
			}
			if privileged {
				for _, origin := range []string{"", "https://elsewhere.invalid"} {
					if post(reviewPath+"accounts", `{"after":""}`, reply.Token, origin, "application/json").Code != 403 {
						t.Fatal("origin")
					}
				}
				if post(reviewPath+"accounts", `{"after":""}`, reply.Token, admissionOrigin, "text/plain").Code != 415 {
					t.Fatal("media")
				}
			}
		}
	}
}
