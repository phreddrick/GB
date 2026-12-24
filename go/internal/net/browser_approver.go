package net

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/phreddrick/GB/go/internal/browseraccount"
	"github.com/phreddrick/GB/go/internal/enrollmentapi"
)

const reviewPath = "/api/local/review/"

type reviewActor interface {
	browseraccount.MembershipReviewer
	DecideRegistration(context.Context, browseraccount.RegistrationDecision) (browseraccount.Design, error)
}

// Deliberately narrow listener routes. Registration-window control, grant
// management, and engine operations remain on the private operator listener.
func (srv *Server) registerReviewer(mux *http.ServeMux, session func(http.ResponseWriter, *http.Request) *jwt.RegisteredClaims) {
	db := srv.browserAccounts.Store()
	actor, ok := srv.game.(reviewActor)
	if db == nil || !ok {
		return
	}
	handle := func(name string, run func(*http.Request, browseraccount.ApproverProof) (any, error)) {
		mux.HandleFunc("POST "+reviewPath+name, func(w http.ResponseWriter, r *http.Request) {
			if !srv.oidc.allowJSONPost(w, r) {
				return
			}
			claims := session(w, r)
			if claims == nil {
				return
			}
			p := browseraccount.ApproverProof{Account: claims.Subject, Generation: claims.ID}
			if !db.Allows(p) {
				http.Error(w, "approval access required", http.StatusForbidden)
				return
			}
			result, e := run(r, p)
			if e != nil {
				if errors.Is(e, browseraccount.ErrConflict) {
					http.Error(w, "request or authority changed", http.StatusConflict)
				} else {
					http.Error(w, "review unavailable", http.StatusServiceUnavailable)
				}
				return
			}
			writeJSON(w, 200, result)
		})
	}
	for _, queue := range []string{"accounts", "designs"} {
		handle(queue, func(r *http.Request, _ browseraccount.ApproverProof) (any, error) {
			var in struct {
				After string `json:"after"`
			}
			if enrollmentapi.DecodeBody(r.Body, &in) != nil || in.After != "" && !enrollmentapi.ID(in.After, 64) {
				return nil, browseraccount.ErrConflict
			}
			if queue == "designs" {
				return db.SubmittedForReview(srv.game.Status().Universe.GameID(), in.After)
			}
			rows, err := db.List(in.After)
			if err != nil {
				return nil, err
			}
			next := ""
			if len(rows) == 50 {
				next = rows[len(rows)-1].ID
			}
			pending := []browseraccount.Request{}
			for _, row := range rows {
				if row.State == "pending" && row.Target.Intent != "link" {
					pending = append(pending, row)
				}
			}
			return struct {
				Requests []browseraccount.Request `json:"requests"`
				Next     string                   `json:"next"`
			}{pending, next}, nil
		})
	}
	for _, op := range []string{"preview", "decide"} {
		handle(op, func(r *http.Request, p browseraccount.ApproverProof) (any, error) {
			var in browseraccount.Decision
			if enrollmentapi.DecodeBody(r.Body, &in) != nil || !in.Valid() {
				return nil, browseraccount.ErrConflict
			}
			if in.Action == "approve" && in.Target.Intent == "new-race" && in.Target.GameID != srv.game.Status().Universe.GameID() {
				return nil, browseraccount.ErrConflict
			}
			in.Approver = &p
			return db.ReviewDecision(r.Context(), actor, in, op == "preview")
		})
	}
	handle("design-decision", func(r *http.Request, p browseraccount.ApproverProof) (any, error) {
		var in browseraccount.RegistrationDecision
		if enrollmentapi.DecodeBody(r.Body, &in) != nil || in.Game != srv.game.Status().Universe.GameID() {
			return nil, browseraccount.ErrConflict
		}
		in.Approver = &p
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		return actor.DecideRegistration(ctx, in)
	})
}
