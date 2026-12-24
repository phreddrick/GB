package browseraccount

import (
	"crypto/rand"
	"time"

	"github.com/phreddrick/GB/go/internal/enrollmentapi"
	"github.com/phreddrick/GB/go/internal/racegen"
	"github.com/phreddrick/GB/go/internal/wirejson"
	bolt "go.etcd.io/bbolt"
	"golang.org/x/crypto/bcrypt"
)

const RegistrationPath = "/api/local/registration"

var designs = []byte("registration-designs-v1")
var windows = []byte("registration-windows-v1")

type Design struct {
	Account  string       `json:"account"`
	Game     string       `json:"game"`
	ID       string       `json:"id"`
	Revision uint64       `json:"revision"`
	State    string       `json:"state"`
	Spec     racegen.Spec `json:"spec"`
	Decided  time.Time    `json:"decided_at"`
}
type registrationRow struct {
	ApprovalGrant string      `json:"approval_grant,omitempty"`
	DeclineGrant  string      `json:"decline_grant,omitempty"`
	ApprovedBy    string      `json:"approved_by,omitempty"`
	DeclinedBy    string      `json:"declined_by,omitempty"`
	Design        Design      `json:"design"`
	RaceHash      string      `json:"race_hash"`
	GovernorHash  string      `json:"governor_hash"`
	Member        *Membership `json:"member,omitempty"`
}
type Registration struct {
	Game   string  `json:"game"`
	Open   bool    `json:"open"`
	Design *Design `json:"design,omitempty"`
}
type DesignEdit struct {
	Game     string       `json:"game"`
	Revision uint64       `json:"revision"`
	Submit   bool         `json:"submit"`
	Spec     racegen.Spec `json:"spec"`
}
type RegistrationDecision struct {
	Approver *ApproverProof `json:"-"`
	Game     string         `json:"game"`
	Account  string         `json:"account"`
	ID       string         `json:"id"`
	Revision uint64         `json:"revision"`
	Action   string         `json:"action"`
}

func designKey(account, world string) string { return account + "/" + world }
func readDesign(tx *bolt.Tx, account, world string) (registrationRow, error) {
	var row registrationRow
	raw := tx.Bucket(designs).Get([]byte(designKey(account, world)))
	if raw != nil && (wirejson.Decode(raw, &row) != nil || row.Design.Account != account || row.Design.Game != world || row.Design.ID == "" || row.Design.Revision == 0) {
		return row, errInvalidDirectory
	}
	return row, nil
}
func (s *Store) Registration(account, world string) (out Registration, err error) {
	out.Game = world
	err = s.db.View(func(tx *bolt.Tx) error {
		if tx.Bucket([]byte("accounts-v1")).Get([]byte(account)) == nil {
			return ErrConflict
		}
		request, e := requestRow([]byte(account), tx.Bucket([]byte("requests-v1")).Get([]byte(account)))
		if e != nil {
			return e
		}
		out.Open = request.State == "approved" && request.Target == (Target{Intent: "new-race", GameID: world}) && tx.Bucket(windows).Get([]byte(world)) != nil
		row, e := readDesign(tx, account, world)
		if e == nil && row.Design.ID != "" {
			out.Design = &row.Design
		}
		return e
	})
	return
}
func (s *Store) Window(world string, open bool) error {
	if !(Target{Intent: "new-race", GameID: world}).Valid() {
		return ErrConflict
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		if open {
			return tx.Bucket(windows).Put([]byte(world), []byte{1})
		}
		return tx.Bucket(windows).Delete([]byte(world))
	})
}
func (s *Store) EditDesign(account string, in DesignEdit) (out Design, err error) {
	if !(Target{Intent: "new-race", GameID: in.Game}).Valid() || in.Submit && !enrollmentapi.Calculate(in.Spec).Valid {
		return out, ErrConflict
	}
	err = s.db.Update(func(tx *bolt.Tx) error {
		if b := tx.Bucket(approvers); b != nil && b.Get([]byte(account)) != nil {
			return ErrConflict
		}
		if tx.Bucket(windows).Get([]byte(in.Game)) == nil {
			return ErrConflict
		}
		request, e := requestRow([]byte(account), tx.Bucket([]byte("requests-v1")).Get([]byte(account)))
		if e != nil || request.State != "approved" || request.Target != (Target{Intent: "new-race", GameID: in.Game}) {
			return ErrConflict
		}
		row, e := readDesign(tx, account, in.Game)
		if e != nil {
			return e
		}
		d := row.Design
		if in.Revision != d.Revision || d.State != "" && d.State != "draft" {
			return ErrConflict
		}
		if d.ID == "" {
			d = Design{ID: rand.Text(), Account: account, Game: in.Game}
		}
		d.Revision++
		d.State = "draft"
		d.Spec = in.Spec
		if in.Submit {
			d.State = "submitted"
		}
		out = d
		row.Design = d
		return saveJSON(tx.Bucket(designs), designKey(account, in.Game), row)
	})
	return
}
func (s *Store) Submitted(world, after string) (out []Design, err error) {
	out = []Design{}
	err = s.db.View(func(tx *bolt.Tx) error {
		cursor := tx.Bucket(designs).Cursor()
		var key, raw []byte
		if after == "" {
			key, raw = cursor.First()
		} else {
			start := designKey(after, world)
			key, raw = cursor.Seek([]byte(start))
			if string(key) == start {
				key, raw = cursor.Next()
			}
		}
		for ; key != nil && len(out) < 50; key, raw = cursor.Next() {
			var row registrationRow
			if wirejson.Decode(raw, &row) != nil || string(key) != designKey(row.Design.Account, row.Design.Game) {
				return errInvalidDirectory
			}
			if row.Design.Game == world && (row.Design.State == "submitted" || row.Design.State == "placing") {
				out = append(out, row.Design)
			}
		}
		return nil
	})
	return
}

// The account ID and username come from the approved directory; the name
// inside the submitted spec is the requested race, not its requester.
type ReviewDesign struct {
	Requester string `json:"requester"`
	Design    Design `json:"design"`
}

func (s *Store) SubmittedForReview(world, after string) ([]ReviewDesign, error) {
	rows, e := s.Submitted(world, after)
	if e != nil {
		return nil, e
	}
	result := make([]ReviewDesign, 0, len(rows))
	directory := s.current.Load()
	for _, d := range rows {
		a := directory.byID[d.Account]
		if a == nil {
			return nil, errInvalidDirectory
		}
		result = append(result, ReviewDesign{a.Username, d})
	}
	return result, nil
}

// BeginPlacement commits the decision and both independent, unusable-by-humans
// credential verifiers before any world transaction. Retries use identical bytes.
func (s *Store) BeginPlacement(d RegistrationDecision) (out Design, raceHash, govHash string, err error) {
	if !enrollmentapi.ID(d.Account, 64) || !enrollmentapi.ID(d.ID, 64) || d.Action != "approve" {
		err = ErrConflict
		return
	}
	err = s.db.Update(func(tx *bolt.Tx) error {
		operator, e := decisionActor(tx, d.Approver, d.Account)
		if e != nil {
			return e
		}
		row, e := readDesign(tx, d.Account, d.Game)
		if e != nil {
			return e
		}
		v := &row.Design
		if v.ID != d.ID || v.Revision != d.Revision {
			return ErrConflict
		}
		switch v.State {
		case "submitted":
			if tx.Bucket(windows).Get([]byte(d.Game)) == nil || !enrollmentapi.Calculate(v.Spec).Valid {
				return ErrConflict
			}
			// Plaintexts are random, independent and discarded; terminal credentials can be separately reset.
			a, e := bcrypt.GenerateFromPassword([]byte(rand.Text()), bcrypt.DefaultCost)
			if e != nil {
				return e
			}
			b, e := bcrypt.GenerateFromPassword([]byte(rand.Text()), bcrypt.DefaultCost)
			if e != nil {
				return e
			}
			row.RaceHash = string(a)
			row.GovernorHash = string(b)
			if tx.Bucket(approvers) != nil {
				row.ApprovedBy = operator
			}
			if d.Approver != nil {
				row.ApprovalGrant = d.Approver.Generation
			}
			v.State = "placing"
			v.Decided = time.Now().UTC()
			if e = saveJSON(tx.Bucket(designs), designKey(d.Account, d.Game), row); e != nil {
				return e
			}
		case "placing", "placed":
			// An earlier private approval already fixed this exact design.
		default:
			return ErrConflict
		}
		out = *v
		raceHash = row.RaceHash
		govHash = row.GovernorHash
		return nil
	})
	return
}

// DeclineUnplaced is used only by the private enrollment actor after it checks
// the world's uncertainty guard and confirms absence of the exact placement.
func (s *Store) DeclineUnplaced(in RegistrationDecision) (d Design, err error) {
	if in.Action != "reject" {
		return d, ErrConflict
	}
	err = s.db.Update(func(tx *bolt.Tx) error {
		operator, e := decisionActor(tx, in.Approver, in.Account)
		if e != nil {
			return e
		}
		row, e := readDesign(tx, in.Account, in.Game)
		if e != nil {
			return e
		}
		d = row.Design
		if d.ID == "" || d.ID != in.ID || d.Revision != in.Revision {
			return ErrConflict
		}
		switch d.State {
		case "declined":
			return nil
		case "placing", "submitted":
		default:
			return ErrConflict
		}
		if tx.Bucket(approvers) != nil {
			row.DeclinedBy = operator
		}
		if in.Approver != nil {
			row.DeclineGrant = in.Approver.Generation
		}
		d.State = "declined"
		d.Decided = time.Now().UTC()
		row.Design = d
		row.RaceHash = ""
		row.GovernorHash = ""
		return saveJSON(tx.Bucket(designs), designKey(in.Account, in.Game), row)
	})
	return
}
func (s *Store) FinishPlacement(d Design, m Membership) error {
	s.decision.Lock()
	defer s.decision.Unlock()
	var next *Directory
	err := s.db.Update(func(tx *bolt.Tx) error {
		row, e := readDesign(tx, d.Account, d.Game)
		if e != nil {
			return e
		}
		if row.Design.ID != d.ID || row.Design.Revision != d.Revision || !m.valid() || m.GameID != d.Game || m.Race != row.Design.Spec.Name || m.Governor != 0 {
			return ErrConflict
		}
		if row.Design.State == "placed" && sameBinding(row.Member, &m) {
			return nil
		}
		if row.Design.State != "placing" {
			return ErrConflict
		}
		row.Member = &m
		row.Design.State = "placed"
		if e = saveJSON(tx.Bucket(designs), designKey(d.Account, d.Game), row); e != nil {
			return e
		}
		next, e = s.projection(tx)
		return e
	})
	if err == nil && next != nil {
		s.current.Store(next)
	}
	return err
}
func addPlacements(tx *bolt.Tx, a *Account) error {
	c := tx.Bucket(designs).Cursor()
	prefix := a.ID + "/"
	for k, v := c.Seek([]byte(prefix)); k != nil && len(k) >= len(prefix) && string(k[:len(prefix)]) == prefix; k, v = c.Next() {
		var row registrationRow
		if wirejson.Decode(v, &row) != nil || row.Design.Account != a.ID || string(k) != designKey(a.ID, row.Design.Game) {
			return errInvalidDirectory
		}
		if row.Design.State == "placed" {
			m := row.Member
			if m == nil || !m.valid() || m.GameID != row.Design.Game || m.Governor != 0 || m.Race != row.Design.Spec.Name || row.Design.Decided.IsZero() {
				return errInvalidDirectory
			}
			a.Memberships = append(a.Memberships, *m)
		} else if row.Member != nil {
			return errInvalidDirectory
		}
	}
	return nil
}

// RegistrationReceipt is the private operator's readback after a decision.
// Old rows can have no actor recorded. Never infer attribution on replay.
type RegistrationReceipt struct {
	ApprovalGrant string `json:"approval_grant,omitempty"`
	DeclineGrant  string `json:"decline_grant,omitempty"`
	Account       string `json:"account"`
	Game          string `json:"game"`
	ID            string `json:"id"`
	Revision      uint64 `json:"revision"`
	State         string `json:"state"`
	ApprovedBy    string `json:"approved_by,omitempty"`
	DeclinedBy    string `json:"declined_by,omitempty"`
}

func (s *Store) RegistrationReceipt(account, world string) (out RegistrationReceipt, err error) {
	err = s.db.View(func(tx *bolt.Tx) error {
		row, e := readDesign(tx, account, world)
		if e != nil {
			return e
		}
		d := row.Design
		if d.ID == "" {
			return ErrConflict
		}
		out = RegistrationReceipt{row.ApprovalGrant, row.DeclineGrant, account, world, d.ID, d.Revision, d.State, row.ApprovedBy, row.DeclinedBy}
		return nil
	})
	return
}
