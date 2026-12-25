package admin

import (
	"errors"
	"io"
	"net/http"

	"github.com/phreddrick/GB/go/internal/browseraccount"
	"github.com/phreddrick/GB/go/internal/enrollmentapi"
	"github.com/phreddrick/GB/go/internal/wirejson"
)

// Both preview and decision require the private operator bearer. The decision
// repeats the immutable request and the actor identity the operator reviewed.
func (s *Server) registerAccountRequests(mux *http.ServeMux) error {
	actor, ok := s.opts.Engine.(browseraccount.MembershipReviewer)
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
	mux.Handle(requestsPath+"/approver-event", s.auth(http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
		var in browseraccount.EventQuery
		if enrollmentapi.DecodeBody(r.Body, &in) != nil {
			writeErr(w, 400, "invalid audit query")
			return
		}
		event, err := db.GrantEvent(in.Account, in.Generation)
		if err != nil {
			accountError(w, err)
			return
		}
		reply(w, "approver-event", event)
	}))
	mux.Handle(requestsPath+"/rebind-approver", s.auth(http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
		var in browseraccount.Rebind
		if enrollmentapi.DecodeBody(r.Body, &in) != nil {
			writeErr(w, 400, "invalid rebind")
			return
		}
		if err := db.RebindRevoked(in); err != nil {
			accountError(w, err)
			return
		}
		reply(w, "rebind-approver", in)
	}))
	for _, op := range []string{"approver", "approver-status"} {
		mux.Handle("/admin/v1/account-requests/"+op, s.auth(http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
			var c browseraccount.ApproverChange
			if enrollmentapi.DecodeBody(r.Body, &c) != nil {
				writeErr(w, 400, "invalid approver change")
				return
			}
			if op == "approver-status" {
				generation, err := db.ApproverGeneration(c.Account, c.External)
				if err != nil {
					accountError(w, err)
					return
				}
				c.Enabled = generation != ""
				reply(w, op, c)
				return
			}
			if err := db.SetApprover(c); err != nil {
				accountError(w, err)
				return
			}
			reply(w, op, c)
		}))
	}
	for _, op := range []string{"preview", "decide"} {
		mux.Handle("/admin/v1/account-requests/"+op, s.auth(http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
			var d browseraccount.Decision
			raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
			if e != nil || wirejson.Decode(raw, &d) != nil || !d.Valid() {
				writeErr(w, 400, "invalid decision")
				return
			}
			row, e := db.ReviewDecision(r.Context(), actor, d, op == "preview")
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
