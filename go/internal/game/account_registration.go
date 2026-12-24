package game

import (
	"context"

	"github.com/phreddrick/GB/go/internal/browseraccount"
	"github.com/phreddrick/GB/go/internal/db"
)

// Both the private operator and the scoped review endpoint use this actor.
// The accounts transaction revalidates a browser grant before durable admission.
func (s *State) DecideRegistration(ctx context.Context, decision browseraccount.RegistrationDecision) (browseraccount.Design, error) {
	if s.Mode() != ModeServing || s.draining.Load() {
		return browseraccount.Design{}, ErrNotServing
	}
	return call(s, ctx, opEnroll, func() (browseraccount.Design, error) {
		var empty browseraccount.Design
		accounts := s.browserAccounts.Store()
		if accounts == nil || s.Mode() != ModeServing || s.draining.Load() || s.accountWorld != decision.Game {
			return empty, ErrNotServing
		}
		if decision.Action == "reject" {
			caller := "browser-" + decision.Account
			if _, err := s.store.EnrollmentAdmission(caller); err != nil {
				return empty, err
			}
			existing, err := s.store.GetPlacement(caller, decision.ID)
			if err != nil || existing != nil {
				return empty, browseraccount.ErrConflict
			}
			return accounts.DeclineUnplaced(decision)
		}
		d, rh, gh, e := accounts.BeginPlacement(decision)
		if e != nil {
			return d, e
		}
		// The caller namespace and credential references are server-owned. No God
		// or Guest bootstrap is possible through this policy.
		auth := EnrollmentAuthorization{CallerID: "browser-" + d.Account, GameID: d.Game, RaceCredentialRef: "race-" + d.ID, GovernorCredentialRef: "governor-" + d.ID}
		req := EnrollmentRequest{RequestID: d.ID, CallerReference: "registration-" + d.ID, GameID: d.Game, Spec: d.Spec}
		policy := EnrollmentPolicy{GameID: d.Game, Authorize: func(in EnrollmentRequest) (EnrollmentAuthorization, error) {
			if in != req {
				return EnrollmentAuthorization{}, browseraccount.ErrConflict
			}
			return auth, nil
		}, Prepare: func(in EnrollmentAuthorization) (EnrollmentCredentials, error) {
			if in != auth {
				return EnrollmentCredentials{}, browseraccount.ErrConflict
			}
			return EnrollmentCredentials{RaceHash: rh, GovernorHash: gh}, nil
		}}
		if d.State == "placed" {
			rec, e := s.store.GetPlacement(auth.CallerID, d.ID)
			if e != nil || rec == nil {
				return empty, browseraccount.ErrConflict
			}
		}
		result, e := s.enrollWithPolicy(req, &policy)
		if e != nil {
			return empty, e
		}
		if result.Outcome != db.EnrollmentCommitted {
			return empty, browseraccount.ErrConflict
		}
		r := s.commandPrincipal(result.Placement.Player, 0)
		if r == nil || r.PlayerNum <= 1 || r.God || r.Guest || r.Name != d.Spec.Name || r.Password != rh || r.Governor[0].Password != gh {
			return empty, browseraccount.ErrConflict
		}
		m := browseraccount.Membership{GameID: d.Game, Player: r.PlayerNum, Race: r.Name, GovernorName: r.Governor[0].Name, CredentialRevision: authRevision(r, 0, true)}
		if e = accounts.FinishPlacement(d, m); e != nil {
			return empty, e
		}
		d.State = "placed"
		return d, nil
	})
}
