package admin

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/phreddrick/GB/go/internal/browseraccount"
	"github.com/phreddrick/GB/go/internal/enrollmentapi"
	"github.com/phreddrick/GB/go/internal/wirejson"
)

type memberReviewer interface {
	ReviewMembership(context.Context, browseraccount.Target) (*browseraccount.Membership, error)
}

// Both preview and decision require the private operator bearer. The decision
// repeats the immutable request and the actor identity the operator reviewed.
func (s *Server) registerAccountRequests(mux *http.ServeMux) error {
	actor, ok := s.opts.Engine.(memberReviewer)
	if !ok {
		return errors.New("durable account decisions require the game actor")
	}
	s.registerDesignAdmin(mux)
	db := s.opts.Accounts
	reply := func(w http.ResponseWriter, op string, result any) {
		st := s.opts.Engine.Status()
		writeJSON(w, http.StatusOK, Response{OK: true, Op: "account-requests." + op, Result: result, Status: &st})
	}
	mux.Handle("/admin/v1/account-requests", s.auth(http.MethodGet, func(w http.ResponseWriter, r *http.Request) {
		after := r.URL.Query().Get("after")
		if after != "" && !enrollmentapi.ID(after, 64) {
			writeErr(w, 400, "invalid cursor")
			return
		}
		rows, err := db.List(after)
		if err != nil {
			writeErr(w, 503, "accounts unavailable")
			return
		}
		reply(w, "list", rows)
	}))
	for _, op := range []string{"preview", "decide"} {
		mux.Handle("/admin/v1/account-requests/"+op, s.auth(http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
			var d browseraccount.Decision
			raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
			if e != nil || wirejson.Decode(raw, &d) != nil || !d.Valid() {
				writeErr(w, 400, "invalid decision")
				return
			}
			row, e := db.Review(d)
			if e != nil {
				accountError(w, e)
				return
			}
			if row.State != "pending" {
				if op == "preview" {
					accountError(w, browseraccount.ErrConflict)
					return
				}
				reply(w, op, row)
				return
			}
			var m *browseraccount.Membership
			if d.Action == "approve" && d.Target.Intent == "link" {
				ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
				defer cancel()
				m, e = actor.ReviewMembership(ctx, d.Target)
				if e != nil {
					accountError(w, e)
					return
				}
			}
			if op == "preview" {
				d.Binding = m
				reply(w, op, d)
				return
			}
			row, e = db.Decide(d, m)
			if e != nil {
				accountError(w, e)
				return
			}
			reply(w, op, row)
		}))
	}
	return nil
}
func accountError(w http.ResponseWriter, err error) {
	if errors.Is(err, browseraccount.ErrConflict) {
		writeErr(w, 409, "request or authority changed")
		return
	}
	writeErr(w, 503, "accounts unavailable")
}
