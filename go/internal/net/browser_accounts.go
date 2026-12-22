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

const accountTTL = 15 * time.Minute

// The account token authenticates only /api/local/account, on this listener
// instance. It cannot mint a gameplay token or redeem a console ticket.
func (srv *Server) registerAccounts(mux *http.ServeMux, origin string, readKey []byte, tickets *consoleTickets) {
	directory := srv.browserAccounts
	mux.HandleFunc("GET "+browseraccount.OptionsPath, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"account_login": directory != nil})
	})
	if directory == nil {
		return
	}
	var sessionKey [32]byte
	rand.Read(sessionKey[:])
	mux.HandleFunc("GET "+browseraccount.SelfPath, func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Values("Authorization")
		if len(auth) != 1 || !strings.HasPrefix(auth[0], "Bearer ") {
			http.Error(w, "sign in required", http.StatusUnauthorized)
			return
		}
		claims := &jwt.RegisteredClaims{}
		tok, err := jwt.ParseWithClaims(strings.TrimPrefix(auth[0], "Bearer "), claims, func(t *jwt.Token) (any, error) { return sessionKey[:], nil }, jwt.WithValidMethods([]string{"HS256"}), jwt.WithAudience("gb/browser-account"), jwt.WithExpirationRequired())
		if err != nil || !tok.Valid || claims.Subject == "" {
			http.Error(w, "sign in required", http.StatusUnauthorized)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"account_id": claims.Subject})
	})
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
		exp := time.Now().Add(accountTTL)
		claims := jwt.RegisteredClaims{Subject: id, Audience: jwt.ClaimStrings{"gb/browser-account"}, ExpiresAt: jwt.NewNumericDate(exp)}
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
	})
}
