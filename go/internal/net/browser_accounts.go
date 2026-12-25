package net

import (
	"context"
	"crypto/rand"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/phreddrick/GB/go/internal/browseraccount"
	"github.com/phreddrick/GB/go/internal/enrollmentapi"
	"github.com/phreddrick/GB/go/internal/wirejson"
)

type accountClaims struct {
	jwt.RegisteredClaims
	BindingVersion string `json:"binding_version,omitempty"`
}

const accountTTL = 15 * time.Minute

// The account token authenticates account reads and registration on this listener
// instance. It cannot mint a gameplay token or redeem a console ticket.
func (srv *Server) registerAccounts(mux *http.ServeMux, origin string, readKey []byte, tickets *consoleTickets) {
	directory := srv.browserAccounts
	mux.HandleFunc("GET "+browseraccount.OptionsPath, func(w http.ResponseWriter, r *http.Request) {
		if directory.Store() != nil {
			writeJSON(w, http.StatusOK, map[string]any{"account_login": true, "request_accounts": true, "request_game": srv.game.Status().Universe.GameID()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"account_login": directory != nil})
	})
	if directory == nil {
		return
	}
	if store := directory.Store(); store != nil {
		srv.registerAccountRequest(mux, origin, store)
	}
	var sessionKey [32]byte
	rand.Read(sessionKey[:])
	session := func(w http.ResponseWriter, r *http.Request) *jwt.RegisteredClaims {
		auth := r.Header.Values("Authorization")
		if len(auth) != 1 || !strings.HasPrefix(auth[0], "Bearer ") {
			http.Error(w, "sign in required", http.StatusUnauthorized)
			return nil
		}
		claims := &accountClaims{}
		tok, err := jwt.ParseWithClaims(strings.TrimPrefix(auth[0], "Bearer "), claims, func(t *jwt.Token) (any, error) { return sessionKey[:], nil }, jwt.WithValidMethods([]string{"HS256"}), jwt.WithAudience("gb/browser-account"), jwt.WithExpirationRequired())
		if err != nil || !tok.Valid || claims.Subject == "" {
			http.Error(w, "sign in required", http.StatusUnauthorized)
			return nil
		}
		if db := directory.Store(); db != nil {
			version, e := db.BindingVersion(claims.Subject, nil)
			if e != nil || version != claims.BindingVersion {
				http.Error(w, "sign in required", http.StatusUnauthorized)
				return nil
			}
		}
		return &claims.RegisteredClaims
	}
	subject := func(w http.ResponseWriter, r *http.Request) string {
		claims := session(w, r)
		if claims == nil {
			return ""
		}
		return claims.Subject
	}
	if store := directory.Store(); store != nil {
		mux.HandleFunc("GET "+browseraccount.RegistrationPath, func(w http.ResponseWriter, r *http.Request) {
			id := subject(w, r)
			if id == "" {
				return
			}
			data, e := store.Registration(id, srv.game.Status().Universe.GameID())
			if e != nil {
				http.Error(w, "registration unavailable", http.StatusServiceUnavailable)
				return
			}
			writeJSON(w, 200, data)
		})
		mux.HandleFunc("POST "+browseraccount.RegistrationPath+"/edit", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Origin") != origin || len(r.Header.Values("Origin")) != 1 {
				http.Error(w, "same origin required", http.StatusForbidden)
				return
			}
			id := subject(w, r)
			if id == "" {
				return
			}
			var in browseraccount.DesignEdit
			if enrollmentapi.DecodeBody(r.Body, &in) != nil || in.Game != srv.game.Status().Universe.GameID() {
				http.Error(w, "invalid game or design", http.StatusBadRequest)
				return
			}
			d, e := store.EditDesign(id, in)
			if e != nil {
				http.Error(w, "registration closed, invalid or changed", http.StatusConflict)
				return
			}
			writeJSON(w, 200, d)
		})
	}
	mux.HandleFunc("GET "+browseraccount.SelfPath, func(w http.ResponseWriter, r *http.Request) {
		claims := session(w, r)
		if claims == nil {
			return
		}
		result := map[string]any{"account_id": claims.Subject}
		if claims.ID != "" && directory.Store() != nil && directory.Store().Allows(browseraccount.ApproverProof{Account: claims.Subject, Generation: claims.ID}) {
			result["review_requests"] = true
		}
		writeJSON(w, http.StatusOK, result)
	})
	issue := func(w http.ResponseWriter, r *http.Request, id string, hasMemberships bool, generation string, identity *browseraccount.External) {
		exp := time.Now().Add(accountTTL)
		version := ""
		if db := directory.Store(); db != nil {
			var e error
			version, e = db.BindingVersion(id, identity)
			if e != nil {
				http.Error(w, "sign in required", http.StatusUnauthorized)
				return
			}
		}
		claims := accountClaims{BindingVersion: version, RegisteredClaims: jwt.RegisteredClaims{ID: generation, Subject: id, Audience: jwt.ClaimStrings{"gb/browser-account"}, ExpiresAt: jwt.NewNumericDate(exp)}}
		session, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(sessionKey[:])
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		reply := struct {
			AccountToken string      `json:"account_token"`
			ExpiresAt    int64       `json:"expires_at"`
			Game         *loginGrant `json:"game,omitempty"`
		}{AccountToken: session, ExpiresAt: exp.Unix()}
		if hasMemberships {
			// Gameplay is optional. A busy turn must leave time for the independent
			// account response within the loopback adapter's three-second deadline.
			ctx, cancel := context.WithTimeout(r.Context(), time.Second)
			defer cancel()
			member, err := srv.game.BrowserMembership(ctx, id)
			if err == nil && member.OK && !member.God {
				var pool *consoleTickets
				if r.Header.Get("X-GB-Console") == "1" {
					pool = tickets
				}
				grant, err := srv.issueLoginGrant(w, readKey, pool, member, member.Governor)
				if err != nil {
					http.Error(w, "internal error", http.StatusInternalServerError)
					return
				}
				reply.Game = &grant
			}
		}
		writeJSON(w, http.StatusOK, reply)
	}
	if srv.oidc != nil && srv.oidc.origin == origin {
		srv.oidc.register(mux, srv, issue)
		srv.registerReviewer(mux, session)
	}
	mux.HandleFunc("POST "+browseraccount.LoginPath, func(w http.ResponseWriter, r *http.Request) {
		if origins := r.Header.Values("Origin"); len(origins) != 1 || origins[0] != origin {
			http.Error(w, "same origin required", http.StatusForbidden)
			return
		}
		var input struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, 4097))
		if err != nil || len(raw) > 4096 || wirejson.Decode(raw, &input) != nil || !enrollmentapi.ID(input.Username, 64) || input.Password == "" || len(input.Password) > 72 || strings.ContainsAny(input.Password, "\x00\r\n") {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		select {
		case srv.accountChecks <- struct{}{}:
			defer func() { <-srv.accountChecks }()
		default:
			http.Error(w, "server busy, retry shortly", http.StatusServiceUnavailable)
			return
		}
		id, hasMemberships := directory.Verify(input.Username, input.Password)
		if id == "" {
			srv.metrics.Logins.Inc("denied")
			http.Error(w, "invalid credentials", http.StatusUnauthorized)
			return
		}
		issue(w, r, id, hasMemberships, "", nil)
	})
}
