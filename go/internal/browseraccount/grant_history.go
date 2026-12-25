package browseraccount

import (
	"crypto/rand"
	"errors"
	"time"

	"github.com/phreddrick/GB/go/internal/enrollmentapi"
	"github.com/phreddrick/GB/go/internal/wirejson"
	bolt "go.etcd.io/bbolt"
)

const formatV1 = "gb-browser-accounts/1"
const formatV2 = "gb-browser-accounts/2"

var ErrAccountFormat = errors.New("unsupported or incomplete browser accounts format")

var grantEvents = []byte("approver-history-v2")

// Upgrade in the first privileged write transaction; failed admission leaves v1 intact.
func enableReviewerFormat(tx *bolt.Tx) error {
	schema := tx.Bucket([]byte("schema"))
	switch string(schema.Get([]byte("format"))) {
	case formatV2:
		return nil
	case formatV1:
		for _, name := range [][]byte{approvers, grantEvents} {
			if _, e := tx.CreateBucket(name); e != nil {
				return e
			}
		}
		return schema.Put([]byte("format"), []byte(formatV2))
	default:
		return ErrAccountFormat
	}
}

type EventQuery struct {
	Account    string `json:"account"`
	Generation string `json:"generation,omitempty"`
}

type GrantEvent struct {
	Account    string    `json:"account"`
	External   External  `json:"external"`
	Generation string    `json:"generation"`
	Previous   string    `json:"previous,omitempty"`
	Action     string    `json:"action"`
	Operator   string    `json:"operator"`
	Changed    time.Time `json:"changed"`
	Receipt    string    `json:"verification_receipt,omitempty"`
}

func transition(tx *bolt.Tx, old approverRow, c ApproverChange, action, receipt string) error {
	row := approverRow{ApproverChange: c, Generation: rand.Text(), Changed: time.Now().UTC(), BindingVersion: old.BindingVersion}
	if action == "rebind" {
		row.BindingVersion = row.Generation
	}
	event := GrantEvent{c.Account, c.External, row.Generation, old.Generation, action, "private-admin", row.Changed, receipt}
	b := tx.Bucket(grantEvents)
	if b.Get([]byte(row.Generation)) != nil {
		return ErrConflict
	}
	if err := saveJSON(b, row.Generation, event); err != nil {
		return err
	}
	return saveJSON(tx.Bucket(approvers), c.Account, row)
}

// GrantEvent reads one link in the operator's audit chain. An omitted generation
// selects its tip, including after revocation; reading never creates a grant.
func (s *Store) GrantEvent(account, gen string) (event GrantEvent, err error) {
	if !enrollmentapi.ID(account, 64) || gen != "" && !enrollmentapi.ID(gen, 64) {
		return event, ErrConflict
	}
	err = s.db.View(func(tx *bolt.Tx) error {
		if tx.Bucket(approvers) == nil {
			return ErrConflict
		}
		if gen == "" {
			var row approverRow
			if wirejson.Decode(tx.Bucket(approvers).Get([]byte(account)), &row) != nil {
				return ErrConflict
			}
			gen = row.Generation
		}
		if wirejson.Decode(tx.Bucket(grantEvents).Get([]byte(gen)), &event) != nil || event.Account != account || event.Generation != gen {
			return ErrConflict
		}
		return nil
	})
	return
}

// Rebind consumes one fresh, pending OIDC account-only receipt. Both the old
// binding and the exact revocation event must match the operator's review.
type Rebind struct {
	Account     string   `json:"account"`
	Revocation  string   `json:"revocation"`
	Previous    External `json:"previous"`
	Replacement External `json:"replacement"`
	Receipt     string   `json:"receipt"`
}

func (s *Store) RebindRevoked(in Rebind) error {
	if !enrollmentapi.ID(in.Account, 64) || !enrollmentapi.ID(in.Receipt, 64) || in.Account == in.Receipt || !enrollmentapi.ID(in.Revocation, 64) || !in.Previous.valid() || !in.Replacement.valid() || in.Previous == in.Replacement {
		return ErrConflict
	}
	return s.db.Update(func(tx *bolt.Tx) error { return rebind(tx, in) })
}
func rebind(tx *bolt.Tx, in Rebind) error {
	b := tx.Bucket(approvers)
	var old approverRow
	if b == nil || wirejson.Decode(b.Get([]byte(in.Account)), &old) != nil || old.Enabled || old.Account != in.Account || old.External != in.Previous || old.Generation != in.Revocation || !eligibleApprover(tx, old.ApproverChange) {
		return ErrConflict
	}
	var event GrantEvent
	if wirejson.Decode(tx.Bucket(grantEvents).Get([]byte(in.Revocation)), &event) != nil || event.Action != "revoke" || event.Account != in.Account || event.Generation != in.Revocation || event.External != in.Previous {
		return ErrConflict
	}
	r, e := requestRow([]byte(in.Receipt), tx.Bucket([]byte("requests-v1")).Get([]byte(in.Receipt)))
	if e != nil || r.State != "pending" || r.Target != (Target{Intent: "account"}) || !sameExternal(r.External, &in.Replacement) || tx.Bucket([]byte("accounts-v1")).Get([]byte(r.ID)) != nil {
		return ErrConflict
	}
	links := tx.Bucket(externalIDs)
	var proof linkRecord
	now := time.Now().UTC()
	if wirejson.Decode(links.Get([]byte("account:"+r.ID)), &proof) != nil || proof.Account != r.ID || proof.Identity != in.Replacement || proof.Source != "request" || proof.Verified.Before(old.Changed) || now.Before(proof.Verified) || now.Sub(proof.Verified) > 15*time.Minute || string(links.Get(in.Replacement.key())) != r.ID {
		return ErrConflict
	}
	names := tx.Bucket([]byte("pending-names-v1"))
	hashes := tx.Bucket([]byte("pending-verifiers-v1"))
	if string(names.Get([]byte(r.Username))) != r.ID || !verifierPattern.Match(hashes.Get([]byte(r.ID))) {
		return errInvalidDirectory
	}
	if e = names.Delete([]byte(r.Username)); e != nil {
		return e
	}
	if e = hashes.Delete([]byte(r.ID)); e != nil {
		return e
	}
	for _, k := range [][]byte{in.Previous.key(), []byte("account:" + in.Account), in.Replacement.key(), []byte("account:" + r.ID)} {
		if e = links.Delete(k); e != nil {
			return e
		}
	}
	if e = saveExternal(links, in.Account, in.Replacement, "operator-rebind"); e != nil {
		return e
	}
	r.State = "rejected"
	r.Operator = "private-admin"
	r.Decided = &now
	if e = saveJSON(tx.Bucket([]byte("requests-v1")), r.ID, r); e != nil {
		return e
	}
	return transition(tx, old, ApproverChange{in.Account, in.Replacement, false}, "rebind", r.ID)
}

func (s *Store) BindingVersion(account string, identity *External) (string, error) {
	var version string
	err := s.db.View(func(tx *bolt.Tx) error {
		if identity != nil && string(tx.Bucket(externalIDs).Get(identity.key())) != account {
			return ErrConflict
		}
		if b := tx.Bucket(approvers); b != nil {
			if raw := b.Get([]byte(account)); raw != nil {
				var row approverRow
				if wirejson.Decode(raw, &row) != nil || row.Account != account {
					return errInvalidDirectory
				}
				version = row.BindingVersion
			}
		}
		return nil
	})
	return version, err
}
