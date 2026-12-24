package browseraccount

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/phreddrick/GB/go/internal/enrollmentapi"
	"github.com/phreddrick/GB/go/internal/model"
	"github.com/phreddrick/GB/go/internal/wirejson"
	bolt "go.etcd.io/bbolt"
	"golang.org/x/crypto/bcrypt"
)

const RequestPath = "/api/local/account-requests"

// Public request targets are claims. Only the administrator and world actor
// together can turn a claim into an authority-bearing Membership.
type Target struct {
	Intent   string `json:"intent"`
	GameID   string `json:"game_id,omitempty"`
	Player   int    `json:"player,omitempty"`
	Race     string `json:"race,omitempty"`
	Governor int    `json:"governor,omitempty"`
}

// Keep governor zero explicit for a link. A missing governor must never
// silently select the race leader. Other intents carry no numeric slots.
func (t Target) MarshalJSON() ([]byte, error) {
	type fields Target
	if t.Intent == "link" {
		return json.Marshal(struct {
			fields
			Governor int `json:"governor"`
		}{fields(t), t.Governor})
	}
	return json.Marshal(fields(t))
}
func (t *Target) UnmarshalJSON(raw []byte) error {
	type fields Target
	var value fields
	if err := wirejson.Decode(raw, &value); err != nil {
		return err
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		return err
	}
	required := 1
	switch value.Intent {
	case "link":
		required = 5
	case "new-race":
		required = 2
	}
	candidate := Target(value)
	if len(keys) != required || !candidate.Valid() {
		return ErrConflict
	}
	*t = candidate
	return nil
}
func (t Target) Valid() bool {
	if t.Intent == "account" {
		return t == (Target{Intent: "account"})
	}
	hex, ok := strings.CutPrefix(t.GameID, "universe-")
	if !ok || !enrollmentapi.IsHexDigest(hex) {
		return false
	}
	if t.Intent == "new-race" {
		return t == (Target{Intent: t.Intent, GameID: t.GameID})
	}
	return t.Intent == "link" && t.Player > 1 && t.Player <= model.MaxPlayers && t.Governor >= 0 && t.Governor <= model.MaxGovernors && len(t.Race) > 0 && len(t.Race) <= 64 && utf8.ValidString(t.Race) && !strings.ContainsAny(t.Race, "\x00\r\n")
}

type Request struct {
	Grant     string      `json:"grant_generation,omitempty"`
	External  *External   `json:"external,omitempty"`
	ID        string      `json:"id"`
	Username  string      `json:"username"`
	Target    Target      `json:"target"`
	State     string      `json:"state"`
	Requested time.Time   `json:"requested_at"`
	Decided   *time.Time  `json:"decided_at,omitempty"`
	Operator  string      `json:"decided_by,omitempty"`
	Binding   *Membership `json:"approved_binding,omitempty"`
}

type Decision struct {
	Approver *ApproverProof `json:"-"`
	External *External      `json:"external,omitempty"`
	ID       string         `json:"id"`
	Username string         `json:"username"`
	Target   Target         `json:"target"`
	Action   string         `json:"action"`
	Binding  *Membership    `json:"binding,omitempty"`
}

func (d Decision) Valid() bool {
	return enrollmentapi.ID(d.ID, 64) && enrollmentapi.ID(d.Username, 64) && d.Target.Valid() && (d.Action == "approve" || d.Action == "reject")
}

var ErrConflict = errors.New("account request context or decision conflict")
var ErrCapacity = errors.New("account request capacity reached")

// The standalone file can be backed up independently of the world. All
// buckets and their encodings belong to this single version, never game.db.
var buckets = []string{"schema", "requests-v1", "pending-names-v1", "pending-verifiers-v1", "accounts-v1"}

type Store struct {
	db       *bolt.DB
	root     *os.Root
	epoch    string
	decision sync.Mutex // serializes durable commit and immutable directory publication
	current  atomic.Pointer[Directory]
}

func (s *Store) Directory() *Directory { return &Directory{durable: s} }
func (d *Directory) Store() *Store {
	if d == nil {
		return nil
	}
	return d.durable
}
func (d *Directory) snapshot() *Directory {
	if s := d.Store(); s != nil {
		return s.current.Load()
	}
	return d
}

func OpenStore(path string) (*Store, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errInvalidDirectory
	}
	parent := filepath.Dir(path)
	real, err := filepath.EvalSymlinks(parent)
	if err != nil || real != parent {
		return nil, errInvalidDirectory
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return nil, err
	}
	s, err := openStoreAt(root, path)
	if err != nil {
		_ = root.Close()
	}
	return s, err
}
func openStoreAt(root *os.Root, path string) (*Store, error) {
	dir, err := root.Stat(".")
	if err != nil || !dir.IsDir() || dir.Mode().Perm()&0077 != 0 {
		return nil, errInvalidDirectory
	}
	info, err := root.Lstat(filepath.Base(path))
	fresh := errors.Is(err, os.ErrNotExist)
	if !fresh && (err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Mode().Perm() != 0600) {
		return nil, errInvalidDirectory
	}
	openChecked := func(name string, flags int, mode os.FileMode) (*os.File, error) {
		if fresh {
			flags |= os.O_EXCL
		} else {
			flags &^= os.O_CREATE
		}
		if name != path {
			return nil, errInvalidDirectory
		}
		f, e := root.OpenFile(filepath.Base(name), flags, mode)
		if e != nil {
			return nil, e
		}
		opened, e := f.Stat()
		if e != nil || !opened.Mode().IsRegular() || opened.Mode().Perm() != 0600 || (!fresh && !os.SameFile(info, opened)) {
			_ = f.Close()
			return nil, errInvalidDirectory
		}
		return f, nil
	}
	db, err := bolt.Open(path, 0600, &bolt.Options{Timeout: time.Second, OpenFile: openChecked})
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, root: root, epoch: rand.Text()}
	err = db.Update(func(tx *bolt.Tx) error {
		if fresh && tx.Bucket([]byte("schema")) == nil {
			// A concurrently opened pre-existing DB must never be repurposed.
			if k, _ := tx.Cursor().First(); k != nil {
				return errInvalidDirectory
			}
			for _, name := range buckets {
				if _, e := tx.CreateBucket([]byte(name)); e != nil {
					return e
				}
			}
			if e := tx.Bucket([]byte("schema")).Put([]byte("format"), []byte("gb-browser-accounts/1")); e != nil {
				return e
			}
		}
		for _, name := range buckets {
			if tx.Bucket([]byte(name)) == nil {
				return errInvalidDirectory
			}
		}
		switch string(tx.Bucket([]byte("schema")).Get([]byte("format"))) {
		case formatV1:
			if tx.Bucket(approvers) != nil || tx.Bucket(grantEvents) != nil {
				return ErrAccountFormat
			}
		case formatV2:
			if tx.Bucket(approvers) == nil || tx.Bucket(grantEvents) == nil {
				return ErrAccountFormat
			}
		default:
			return ErrAccountFormat
		}
		for _, bucket := range [][]byte{designs, windows, externalIDs} {
			if _, e := tx.CreateBucketIfNotExists(bucket); e != nil {
				return e
			}
		}
		directory, e := s.projection(tx)
		if e == nil {
			s.current.Store(directory)
		}
		return e
	})
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}
func (s *Store) Close() error { return errors.Join(s.db.Close(), s.root.Close()) }

func (s *Store) projection(tx *bolt.Tx) (*Directory, error) {
	var rows []Account
	err := tx.Bucket([]byte("accounts-v1")).ForEach(func(k, b []byte) error {
		var a Account
		if wirejson.Decode(b, &a) != nil || a.ID != string(k) {
			return errInvalidDirectory
		}
		approved, e := requestRow(k, tx.Bucket([]byte("requests-v1")).Get(k))
		if e != nil || approved.State != "approved" || approved.Username != a.Username ||
			string(tx.Bucket([]byte("pending-names-v1")).Get([]byte(a.Username))) != a.ID ||
			(approved.Binding == nil && len(a.Memberships) != 0) ||
			(approved.Binding != nil && (len(a.Memberships) != 1 || a.Memberships[0] != *approved.Binding)) {
			return errInvalidDirectory
		}
		if e := addPlacements(tx, &a); e != nil {
			return e
		}
		rows = append(rows, a)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return buildDirectory(rows, s.epoch)
}

func saveJSON(b *bolt.Bucket, key string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return b.Put([]byte(key), raw)
}

// Submit never reveals whether the username is pending or already approved.
// The existing request, verifier and target cannot be replaced by a retry.
func (s *Store) Submit(username, password string, target Target) (string, error) {
	return s.submit(username, password, target, nil)
}
func (s *Store) submit(username, password string, target Target, external *External) (string, error) {
	if !enrollmentapi.ID(username, 64) || !target.Valid() || len(password) < 12 || len(password) > 72 || !utf8.ValidString(password) || strings.ContainsAny(password, "\x00\r\n") {
		return "", ErrConflict
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	receipt := rand.Text()
	err = s.db.Update(func(tx *bolt.Tx) error {
		requests := tx.Bucket([]byte("requests-v1"))
		// Sequence bounds lifetime storage, including rejected requests and audit.
		if requests.Sequence() >= 65536 {
			return ErrCapacity
		}
		names := tx.Bucket([]byte("pending-names-v1"))
		if names.Get([]byte(username)) != nil || external != nil && tx.Bucket(externalIDs).Get(external.key()) != nil {
			return nil
		}
		if _, e := requests.NextSequence(); e != nil {
			return e
		}
		id := receipt
		if requests.Get([]byte(id)) != nil {
			return ErrConflict
		}
		r := Request{ID: id, Username: username, Target: target, State: "pending", Requested: time.Now().UTC()}
		if external != nil {
			r.External = external
			if e := saveExternal(tx.Bucket(externalIDs), id, *external, "request"); e != nil {
				return e
			}
		}
		if e := saveJSON(requests, id, r); e != nil {
			return e
		}
		if e := tx.Bucket([]byte("pending-verifiers-v1")).Put([]byte(id), hash); e != nil {
			return e
		}
		return names.Put([]byte(username), []byte(id))
	})
	if err != nil {
		return "", err
	}
	return receipt, nil
}

func requestRow(key, b []byte) (Request, error) {
	var r Request
	if b == nil || wirejson.Decode(b, &r) != nil || r.ID != string(key) || !r.Valid() {
		return r, errInvalidDirectory
	}
	return r, nil
}

func (d Decision) Matches(other Decision) bool {
	return sameExternal(d.External, other.External) && d.ID == other.ID && d.Username == other.Username && d.Action == other.Action && d.Target == other.Target
}
func (d Decision) Reviewed() bool {
	if !d.Valid() {
		return false
	}
	if d.Action != "approve" || d.Target.Intent != "link" {
		return d.Binding == nil
	}
	m := d.Binding
	t := d.Target
	return m != nil && m.valid() && m.GameID == t.GameID && m.Race == t.Race && m.Player == t.Player && m.Governor == t.Governor
}
func (r Request) Valid() bool {
	if r.External != nil && !r.External.valid() {
		return false
	}
	if r.Requested.IsZero() || !enrollmentapi.ID(r.ID, 64) || !enrollmentapi.ID(r.Username, 64) || !r.Target.Valid() {
		return false
	}
	if r.State == "pending" {
		return r.Decided == nil && r.Operator == "" && r.Binding == nil && r.Grant == ""
	}
	account, named := strings.CutPrefix(r.Operator, "account:")
	validOperator := r.Operator == "private-admin" && r.Grant == "" || named && enrollmentapi.ID(account, 64) && enrollmentapi.ID(r.Grant, 64)
	if r.Decided == nil || !validOperator || (r.State != "approved" && r.State != "rejected") {
		return false
	}
	action := "reject"
	if r.State == "approved" {
		action = "approve"
	}
	return (Decision{ID: r.ID, Username: r.Username, Target: r.Target, Action: action, Binding: r.Binding}).Reviewed()
}
func (r Request) Confirms(d Decision) bool {
	return sameExternal(r.External, d.External) && r.Valid() && d.Reviewed() && r.State == decisionState(d.Action) && r.ID == d.ID && r.Username == d.Username && r.Target == d.Target && sameBinding(r.Binding, d.Binding)
}

// List is private, bounded and ordered by an opaque request ID for pagination.
func (s *Store) List(after string) ([]Request, error) {
	out := []Request{}
	err := s.db.View(func(tx *bolt.Tx) error {
		c := tx.Bucket([]byte("requests-v1")).Cursor()
		k, v := c.Seek([]byte(after))
		if after != "" && string(k) == after {
			k, v = c.Next()
		}
		for ; k != nil && len(out) < 50; k, v = c.Next() {
			r, e := requestRow(k, v)
			if e != nil {
				return e
			}
			out = append(out, r)
		}
		return nil
	})
	return out, err
}

func decisionRow(tx *bolt.Tx, d Decision) (Request, error) {
	if d.Approver != nil && (d.Target.Intent == "link" || d.Approver.check(tx) != nil) {
		return Request{}, ErrConflict
	}
	key := []byte(d.ID)
	data := tx.Bucket([]byte("requests-v1")).Get(key)
	if data == nil {
		return Request{}, ErrConflict
	}
	r, e := requestRow(key, data)
	if e != nil {
		return Request{}, e
	}
	if !d.Valid() || !sameExternal(r.External, d.External) || r.Username != d.Username || r.Target != d.Target || (r.State != "pending" && r.State != decisionState(d.Action)) {
		return Request{}, ErrConflict
	}
	if r.State != "pending" && !sameBinding(d.Binding, r.Binding) {
		return Request{}, ErrConflict
	}
	return r, nil
}
func sameBinding(a, b *Membership) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}
func decisionState(action string) string {
	if action == "approve" {
		return "approved"
	}
	return "rejected"
}

// Review returns an already recorded identical decision even after replacement
// of the requested world. A pending decision is checked again inside Decide.
func (s *Store) Review(d Decision) (r Request, err error) {
	err = s.db.View(func(tx *bolt.Tx) error { var e error; r, e = decisionRow(tx, d); return e })
	return
}

func (s *Store) Decide(d Decision, member *Membership) (Request, error) {
	s.decision.Lock()
	defer s.decision.Unlock()
	var result Request
	var next *Directory
	err := s.db.Update(func(tx *bolt.Tx) error {
		operator, e := decisionActor(tx, d.Approver, d.ID)
		if e != nil {
			return e
		}
		r, e := decisionRow(tx, d)
		if e != nil {
			return e
		}
		if r.State != "pending" {
			result = r
			return nil
		}
		names := tx.Bucket([]byte("pending-names-v1"))
		hashes := tx.Bucket([]byte("pending-verifiers-v1"))
		hash := hashes.Get([]byte(r.ID))
		if string(names.Get([]byte(r.Username))) != r.ID || !verifierPattern.Match(hash) {
			return errInvalidDirectory
		}
		if !d.Reviewed() || !sameBinding(member, d.Binding) {
			return ErrConflict
		}
		r.Binding = member
		if d.Action == "approve" {
			a := Account{ID: r.ID, Username: r.Username, Verifier: string(hash), Memberships: []Membership{}}
			if r.Target.Intent == "link" {
				if _, exists := s.current.Load().byMember[memberKey{member.GameID, member.Player, member.Governor}]; exists {
					return ErrConflict
				}
				a.Memberships = []Membership{*member}
			} else if member != nil {
				return ErrConflict
			}
			if e = saveJSON(tx.Bucket([]byte("accounts-v1")), r.ID, a); e != nil {
				return e
			}
		} else if e = names.Delete([]byte(r.Username)); e != nil {
			return e
		}
		if d.Action == "reject" && r.External != nil {
			b := tx.Bucket(externalIDs)
			if string(b.Get(r.External.key())) != r.ID {
				return errInvalidDirectory
			}
			if e = b.Delete([]byte("account:" + r.ID)); e != nil {
				return e
			}
			if e = b.Delete(r.External.key()); e != nil {
				return e
			}
		}
		if e = hashes.Delete([]byte(r.ID)); e != nil {
			return e
		}
		stamp := time.Now().UTC()
		r.State = decisionState(d.Action)
		r.Operator = operator
		if d.Approver != nil {
			r.Grant = d.Approver.Generation
		}
		r.Decided = &stamp
		result = r
		if e := saveJSON(tx.Bucket([]byte("requests-v1")), r.ID, r); e != nil {
			return e
		}
		if d.Action == "approve" {
			next, e = s.projection(tx)
			return e
		}
		return nil
	})
	if err != nil {
		return Request{}, err
	}
	if next != nil {
		s.current.Store(next)
	}
	return result, nil
}
