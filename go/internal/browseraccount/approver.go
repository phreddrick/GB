package browseraccount

import (
	"context"
	"strings"
	"time"

	"github.com/phreddrick/GB/go/internal/enrollmentapi"
	"github.com/phreddrick/GB/go/internal/wirejson"
	bolt "go.etcd.io/bbolt"
)

var approvers = []byte("oidc-approvers-v1")

// ApproverChange is accepted only on the private operator interface. Identity
// must already be linked by the verified OIDC callback and approval flow.
type ApproverChange struct {
	Account  string   `json:"account"`
	External External `json:"external"`
	Enabled  bool     `json:"enabled"`
}

type approverRow struct {
	ApproverChange `json:"grant"`
	Generation     string    `json:"generation"`
	BindingVersion string    `json:"binding_version,omitempty"`
	Changed        time.Time `json:"changed"`
}

// A proof is constructed by the server from a listener-signed account session.
// The generation changes on revocation and is never restored on a later grant.
type ApproverProof struct{ Account, Generation string }

func eligibleApprover(tx *bolt.Tx, c ApproverChange) bool {
	if !enrollmentapi.ID(c.Account, 64) || !c.External.valid() {
		return false
	}
	k := []byte(c.Account)
	req, e := requestRow(k, tx.Bucket([]byte("requests-v1")).Get(k))
	if e != nil || req.State != "approved" || req.Target != (Target{Intent: "account"}) {
		return false
	}
	var a Account
	if wirejson.Decode(tx.Bucket([]byte("accounts-v1")).Get(k), &a) != nil || a.ID != c.Account || len(a.Memberships) != 0 {
		return false
	}
	// Even a stray design for this account-only request is inconsistent.
	prefix := c.Account + "/"
	key, _ := tx.Bucket(designs).Cursor().Seek([]byte(prefix))
	if strings.HasPrefix(string(key), prefix) {
		return false
	}
	b := tx.Bucket(externalIDs)
	var link linkRecord
	return string(b.Get(c.External.key())) == c.Account && wirejson.Decode(b.Get([]byte("account:"+c.Account)), &link) == nil && link.Account == c.Account && link.Identity == c.External && !link.Verified.IsZero() && (link.Source == "request" || link.Source == "reauthenticated" || link.Source == "operator-rebind")
}

func (s *Store) SetApprover(c ApproverChange) error {
	if !enrollmentapi.ID(c.Account, 64) || !c.External.valid() {
		return ErrConflict
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		var old approverRow
		if err := enableReviewerFormat(tx); err != nil {
			return err
		}
		b := tx.Bucket(approvers)
		if raw := b.Get([]byte(c.Account)); raw != nil {
			if wirejson.Decode(raw, &old) != nil || old.Account != c.Account || old.External != c.External {
				return ErrConflict
			}
		}
		if c.Enabled && !eligibleApprover(tx, c) || !c.Enabled && old.Generation == "" {
			return ErrConflict
		}
		if old.Generation != "" && old.Enabled == c.Enabled {
			return nil
		}
		action := "grant"
		if !c.Enabled {
			action = "revoke"
		}
		return transition(tx, old, c, action, "")
	})
}

func activeApprover(tx *bolt.Tx, account string) (row approverRow, ok bool) {
	b := tx.Bucket(approvers)
	if b == nil {
		return row, false
	}
	raw := b.Get([]byte(account))
	var event GrantEvent
	ok = raw != nil && wirejson.Decode(raw, &row) == nil && row.Enabled && row.Account == account && row.Generation != "" && eligibleApprover(tx, row.ApproverChange) && wirejson.Decode(tx.Bucket(grantEvents).Get([]byte(row.Generation)), &event) == nil && event.Action == "grant" && event.Generation == row.Generation && event.Account == account && event.External == row.External
	return
}
func (s *Store) ApproverGeneration(account string, x External) (generation string, err error) {
	if !enrollmentapi.ID(account, 64) || !x.valid() {
		return "", ErrConflict
	}
	err = s.db.View(func(tx *bolt.Tx) error {
		row, ok := activeApprover(tx, account)
		if ok && row.External == x {
			generation = row.Generation
		}
		return nil
	})
	return
}
func (p ApproverProof) check(tx *bolt.Tx) error {
	row, ok := activeApprover(tx, p.Account)
	if !ok || row.Generation != p.Generation {
		return ErrConflict
	}
	return nil
}
func (s *Store) Allows(p ApproverProof) bool { return p.Generation != "" && s.db.View(p.check) == nil }

func decisionActor(tx *bolt.Tx, p *ApproverProof, target string) (string, error) {
	if p == nil {
		return "private-admin", nil
	}
	if p.Account == target || p.check(tx) != nil {
		return "", ErrConflict
	}
	return "account:" + p.Account, nil
}

type MembershipReviewer interface {
	ReviewMembership(context.Context, Target) (*Membership, error)
}

// ReviewDecision is shared by both admission paths. Never use a client-supplied
// binding as a substitute for an actor review at decision time.
func (s *Store) ReviewDecision(ctx context.Context, actor MembershipReviewer, d Decision, preview bool) (any, error) {
	row, e := s.Review(d)
	if e != nil {
		return nil, e
	}
	if row.State != "pending" {
		if preview {
			return nil, ErrConflict
		}
		return row, nil
	}
	var m *Membership
	if d.Action == "approve" && d.Target.Intent == "link" {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		m, e = actor.ReviewMembership(ctx, d.Target)
		if e != nil {
			return nil, e
		}
	}
	if preview {
		d.Binding = m
		return d, nil
	}
	return s.Decide(d, m)
}
