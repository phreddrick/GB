package browseraccount

import (
	"crypto/rand"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/phreddrick/GB/go/internal/wirejson"
	bolt "go.etcd.io/bbolt"
)

// Email, preferred_username and display names are deliberately absent.
type External struct {
	Issuer  string `json:"issuer"`
	Subject string `json:"subject"`
}

var externalIDs = []byte("oidc-identities-v1")

func sameExternal(a, b *External) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}
func (x External) valid() bool {
	return strings.HasPrefix(x.Issuer, "https://") && len(x.Issuer) <= 2048 && len(x.Subject) > 0 && len(x.Subject) <= 255 && utf8.ValidString(x.Subject) && !strings.ContainsAny(x.Issuer+x.Subject, "\x00\r\n")
}
func (x External) key() []byte { b, _ := json.Marshal([2]string{x.Issuer, x.Subject}); return b }

type linkRecord struct {
	Identity External  `json:"identity"`
	Account  string    `json:"account"`
	Source   string    `json:"source"`
	Verified time.Time `json:"verified_at"`
}

func saveExternal(b *bolt.Bucket, id string, x External, source string) error {
	key := []byte("account:" + id)
	if raw := b.Get(key); raw != nil {
		var row linkRecord
		if wirejson.Decode(raw, &row) != nil || row.Account != id || row.Identity != x || string(b.Get(x.key())) != id {
			return ErrConflict
		}
		return nil
	}
	if b.Get(x.key()) != nil {
		return ErrConflict
	}
	if e := saveJSON(b, string(key), linkRecord{x, id, source, time.Now().UTC()}); e != nil {
		return e
	}
	return b.Put(x.key(), []byte(id))
}

func (s *Store) SubmitExternal(name string, target Target, x External) (string, error) {
	if !x.valid() {
		return "", ErrConflict
	}
	// An external-only applicant has no usable local password.
	return s.submit(name, rand.Text(), target, &x)
}
func (s *Store) ExternalAccount(x External) (string, bool) {
	if !x.valid() {
		return "", false
	}
	var id string
	if e := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(externalIDs)
		id = string(b.Get(x.key()))
		var row linkRecord
		if id == "" || wirejson.Decode(b.Get([]byte("account:"+id)), &row) != nil || row.Account != id || row.Identity != x || row.Verified.IsZero() || (row.Source != "request" && row.Source != "reauthenticated" && row.Source != "operator-rebind") {
			return ErrConflict
		}
		return nil
	}); e != nil {
		return "", false
	}
	a := s.current.Load().byID[id]
	if a == nil {
		return "", false
	}
	return a.ID, len(a.Memberships) > 0
}

// LinkAuthenticated requires fresh local password authentication of an already
// approved account and fresh provider proof in the same browser-bound flow.
func (s *Store) LinkAuthenticated(id string, x External) error {
	if !x.valid() || s.current.Load().byID[id] == nil {
		return ErrConflict
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(externalIDs)
		if prev := b.Get(x.key()); prev != nil && string(prev) != id {
			return ErrConflict
		}
		if tx.Bucket([]byte("accounts-v1")).Get([]byte(id)) == nil {
			return ErrConflict
		}
		return saveExternal(b, id, x, "reauthenticated")
	})
}
