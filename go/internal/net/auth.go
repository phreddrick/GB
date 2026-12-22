package net

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/phreddrick/GB/go/internal/enrollmentapi"
	"github.com/phreddrick/GB/go/internal/model"
	"github.com/phreddrick/GB/go/internal/wirejson"
)

const tokenTTL = 7 * 24 * time.Hour // tokens valid for 7 days

// Claims are the JWT payload fields embedded in every token.
type Claims struct {
	jwt.RegisteredClaims
	PlayerNum int    `json:"player_num"`
	Governor  int    `json:"governor"`
	God       bool   `json:"god"`
	Revision  string `json:"revision"`
}

func (c *Claims) identity() Identity {
	return Identity{PlayerNum: c.PlayerNum, Governor: c.Governor, God: c.God, Revision: c.Revision, ExpiresAt: c.ExpiresAt.Unix()}
}

// issueToken creates a signed JWT for the given player/governor.
func issueToken(key []byte, playerNum, governor int, god bool, revision string) (string, error) {
	now := time.Now()
	claims := Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(tokenTTL)),
		},
		PlayerNum: playerNum,
		Governor:  governor,
		God:       god,
		Revision:  revision,
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return tok.SignedString(key)
}

// parseToken validates a JWT string and returns its claims.
func parseToken(key []byte, tokenStr string) (*Claims, error) {
	tok, err := jwt.ParseWithClaims(tokenStr, &Claims{}, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
		}
		return key, nil
	}, jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired())
	if err != nil {
		return nil, err
	}
	claims, ok := tok.Claims.(*Claims)
	if !ok || !tok.Valid || claims.ExpiresAt == nil || !enrollmentapi.IsHexDigest(claims.Revision) || claims.PlayerNum < 1 || claims.PlayerNum > model.MaxPlayers || claims.Governor < 0 || claims.Governor > model.MaxGovernors {
		return nil, errors.New("invalid token")
	}
	return claims, nil
}

// tokenFromRequest extracts the Bearer token from the Authorization header,
// falling back to the "token" query parameter (useful for WS upgrade URLs).
func tokenFromRequest(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	if strings.HasPrefix(auth, "Bearer ") {
		return strings.TrimPrefix(auth, "Bearer ")
	}
	return r.URL.Query().Get("token")
}

// handleLogin handles POST /auth/login.
// Body: {"race": "Zorgons", "password": "secret", "governor": 0}
// Response: {"token": "eyJ..."}
func (srv *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	srv.login(w, r, []byte(srv.cfg.JWTSecret), nil)
}

func (srv *Server) login(w http.ResponseWriter, r *http.Request, key []byte, tickets *consoleTickets) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Race             string  `json:"race"`
		Governor         int     `json:"governor"`
		Password         *string `json:"password,omitempty"`
		RacePassword     *string `json:"race_password,omitempty"`
		GovernorPassword *string `json:"governor_password,omitempty"`
	}
	data, readErr := io.ReadAll(io.LimitReader(r.Body, 4097))
	if readErr != nil || len(data) > 4096 || wirejson.Decode(data, &req) != nil || req.Race == "" || req.Governor < 0 || req.Governor > model.MaxGovernors {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	legacy := req.Password != nil && req.RacePassword == nil && req.GovernorPassword == nil
	dual := req.Password == nil && req.RacePassword != nil && req.GovernorPassword != nil
	if !legacy && !dual {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	valid := func(s *string) bool {
		return s != nil && len(*s) > 0 && len(*s) <= 72 && !strings.ContainsAny(*s, "\x00\r\n")
	}
	if legacy && !valid(req.Password) || dual && (!valid(req.RacePassword) || !valid(req.GovernorPassword)) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	var authResp AuthResult
	var err error
	if dual {
		authResp, err = srv.game.AuthenticateDual(ctx, req.Race, *req.RacePassword, *req.GovernorPassword, req.Governor)
	} else {
		authResp, err = srv.game.Authenticate(ctx, req.Race, *req.Password, req.Governor)
	}
	if err != nil {
		srv.metrics.Logins.Inc("unavailable")
		http.Error(w, "server busy, retry shortly", http.StatusServiceUnavailable)
		return
	}
	if !authResp.OK {
		srv.metrics.Logins.Inc("denied")
		http.Error(w, "invalid credentials", http.StatusUnauthorized)
		return
	}

	reply, err := srv.issueLoginGrant(w, key, tickets, authResp, req.Governor)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, reply)
}

type loginGrant struct {
	Token           string `json:"token"`
	CommandTicket   string `json:"command_ticket,omitempty"`
	ExpiresAt       int64  `json:"expires_at,omitempty"`
	CommandMaxBytes int64  `json:"command_max_bytes,omitempty"`
}

func (srv *Server) issueLoginGrant(w http.ResponseWriter, key []byte, tickets *consoleTickets, authResp AuthResult, governor int) (loginGrant, error) {
	now := time.Now()
	token, err := issueToken(key, authResp.PlayerNum, governor, authResp.God, authResp.Revision)
	if err != nil {
		srv.metrics.Logins.Inc("error")
		return loginGrant{}, err
	}
	srv.metrics.Logins.Inc("ok")

	reply := loginGrant{Token: token}
	if tickets != nil {
		reply.ExpiresAt = now.Add(tokenTTL).Unix()
		reply.CommandMaxBytes = srv.cfg.WSMaxMessageBytes
		reply.CommandTicket = tickets.issue(Identity{PlayerNum: authResp.PlayerNum, Governor: governor,
			God: authResp.God, Revision: authResp.Revision, ExpiresAt: reply.ExpiresAt}, now)
		if authResp.God {
			w.Header().Set("X-GB-Console-Status", "ineligible")
		} else if reply.CommandTicket == "" {
			w.Header().Set("X-GB-Console-Status", "busy")
		}
	}
	return reply, nil
}
