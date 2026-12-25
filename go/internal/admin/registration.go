package admin

import (
	"context"
	"net/http"

	"github.com/phreddrick/GB/go/internal/browseraccount"
	"github.com/phreddrick/GB/go/internal/enrollmentapi"
)

func (s *Server) registerDesignAdmin(mux *http.ServeMux) {
	const path = "/admin/v1/registration"
	mux.Handle(path+"/window", s.auth(http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Game string `json:"game"`
			Open bool   `json:"open"`
		}
		if enrollmentapi.DecodeBody(r.Body, &in) != nil || in.Game != s.opts.Engine.Status().Universe.GameID() {
			writeErr(w, 409, "wrong game")
			return
		}
		if err := s.opts.Accounts.Window(in.Game, in.Open); err != nil {
			accountError(w, err)
			return
		}
		writeJSON(w, 200, in)
	}))
	mux.Handle(path+"/queue", s.auth(http.MethodGet, func(w http.ResponseWriter, r *http.Request) {
		after := r.URL.Query().Get("after")
		if after != "" && !enrollmentapi.ID(after, 64) {
			writeErr(w, 400, "invalid queue cursor")
			return
		}
		rows, e := s.opts.Accounts.Submitted(s.opts.Engine.Status().Universe.GameID(), after)
		if e != nil {
			accountError(w, e)
			return
		}
		writeJSON(w, 200, rows)
	}))
	mux.Handle(path+"/receipt", s.auth(http.MethodGet, func(w http.ResponseWriter, r *http.Request) {
		account := r.URL.Query().Get("account")
		game := r.URL.Query().Get("game")
		if !enrollmentapi.ID(account, 64) || game != s.opts.Engine.Status().Universe.GameID() {
			writeErr(w, 400, "invalid registration context")
			return
		}
		receipt, e := s.opts.Accounts.RegistrationReceipt(account, game)
		if e != nil {
			accountError(w, e)
			return
		}
		writeJSON(w, 200, receipt)
	}))
	mux.Handle(path+"/decision", s.auth(http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
		var in browseraccount.RegistrationDecision
		if enrollmentapi.DecodeBody(r.Body, &in) != nil {
			writeErr(w, 400, "invalid decision")
			return
		}
		actor, ok := s.opts.Engine.(interface {
			DecideRegistration(context.Context, browseraccount.RegistrationDecision) (browseraccount.Design, error)
		})
		if !ok {
			writeErr(w, 503, "enrollment unavailable")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), s.opts.OpTimeout)
		defer cancel()
		d, e := actor.DecideRegistration(ctx, in)
		if e != nil {
			accountError(w, e)
			return
		}
		writeJSON(w, 200, d)
	}))
}
