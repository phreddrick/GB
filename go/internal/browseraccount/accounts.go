// Package browseraccount describes a private, operator-provisioned account
// directory. An approved account can exist without belonging to any game.
package browseraccount

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"github.com/phreddrick/GB/go/internal/enrollmentapi"
	"github.com/phreddrick/GB/go/internal/model"
	"github.com/phreddrick/GB/go/internal/wirejson"
	"golang.org/x/crypto/bcrypt"
)

const (
	OptionsPath = "/api/local/account-options"
	LoginPath   = "/auth/account"
	SelfPath    = "/api/local/account"
)

type Membership struct {
	GameID             string `json:"game_id"`
	Player             int    `json:"player"`
	Race               string `json:"race"`
	Governor           int    `json:"governor"`
	GovernorName       string `json:"governor_name"`
	CredentialRevision string `json:"credential_revision"`
}
type Account struct {
	ID          string       `json:"id"`
	Username    string       `json:"username"`
	Verifier    string       `json:"verifier"`
	Memberships []Membership `json:"memberships"`
}
type Directory struct {
	durable  *Store
	byName   map[string]*Account
	byID     map[string]*Account
	byMember map[memberKey]grant
}
type memberKey struct {
	world            string
	player, governor int
}

type grant struct {
	membership      Membership
	revision        string
	accountVerifier string
}

func (m Membership) valid() bool {
	world, ok := strings.CutPrefix(m.GameID, "universe-")
	return ok && enrollmentapi.IsHexDigest(world) && enrollmentapi.IsHexDigest(m.CredentialRevision) &&
		m.Player > 1 && m.Player <= model.MaxPlayers && m.Governor >= 0 && m.Governor <= model.MaxGovernors &&
		m.Race != "" && !strings.ContainsAny(m.Race+m.GovernorName, "\x00\r\n")
}

var errInvalidDirectory = errors.New("invalid browser account directory")
var verifierPattern = regexp.MustCompile(`^\$2[aby]\$10\$[./A-Za-z0-9]{21}[.Oeu][./A-Za-z0-9]{30}[.CGKOSWaeimquy26]$`)

func Decode(data []byte) (*Directory, error) {
	var file struct {
		Version  int       `json:"version"`
		Accounts []Account `json:"accounts"`
	}
	if wirejson.Decode(data, &file) != nil || file.Version != 1 || len(file.Accounts) > 256 {
		return nil, errInvalidDirectory
	}
	return buildDirectory(file.Accounts, rand.Text())
}

func buildDirectory(accounts []Account, epoch string) (*Directory, error) {
	d := &Directory{byName: make(map[string]*Account), byID: make(map[string]*Account), byMember: make(map[memberKey]grant)}
	seenHash := map[string]bool{}
	for i := range accounts {
		a := &accounts[i]
		if !enrollmentapi.ID(a.ID, 64) || !enrollmentapi.ID(a.Username, 64) || d.byID[a.ID] != nil || d.byName[a.Username] != nil || seenHash[a.Verifier] || !verifierPattern.MatchString(a.Verifier) {
			return nil, errInvalidDirectory
		}
		if cost, err := bcrypt.Cost([]byte(a.Verifier)); err != nil || cost != bcrypt.DefaultCost {
			return nil, errInvalidDirectory
		}
		seenHash[a.Verifier] = true
		d.byID[a.ID], d.byName[a.Username] = a, a
		worlds := map[string]bool{}
		for _, m := range a.Memberships {
			key := memberKey{m.GameID, m.Player, m.Governor}
			if _, exists := d.byMember[key]; exists || worlds[m.GameID] || !m.valid() {
				return nil, errInvalidDirectory
			}
			// The current authority revision is compiled once. Revalidation on the actor
			// only compares live fields; it performs no password hashing or JSON encoding.
			data, _ := json.Marshal([]any{"gb/browser-account/game/v1", epoch, a.ID, m})
			sum := sha256.Sum256(data)
			d.byMember[key] = grant{membership: m, revision: hex.EncodeToString(sum[:]), accountVerifier: a.Verifier}
			worlds[m.GameID] = true
		}
	}
	return d, nil
}

func (d *Directory) Verify(username, password string) (id string, hasMemberships bool) {
	// An unknown username costs the same bcrypt work as a wrong password.
	hash := "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"
	d = d.snapshot()
	var a *Account
	if d != nil {
		a = d.byName[username]
	}
	if a != nil {
		hash = a.Verifier
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil || a == nil {
		return "", false
	}
	return a.ID, len(a.Memberships) > 0
}

func (d *Directory) Membership(id, world string) (Membership, bool) {
	d = d.snapshot()
	if d != nil && d.byID[id] != nil {
		for _, m := range d.byID[id].Memberships {
			if m.GameID == world {
				return m, true
			}
		}
	}
	return Membership{}, false
}

// BoundRevision binds gameplay credentials to exactly one membership and the
// current credential revision. A process-local epoch also invalidates old
// gameplay grants across account file reloads (including remove/re-add).
func (d *Directory) BoundRevision(world string, r *model.Race, g int, revision string) string {
	d = d.snapshot()
	if d == nil || r == nil || r.God || r.Guest || g < 0 || g >= len(r.Governor) {
		return ""
	}
	binding, ok := d.byMember[memberKey{world, r.PlayerNum, g}]
	m := binding.membership
	if !ok || m.Race != r.Name || m.GovernorName != r.Governor[g].Name || m.CredentialRevision != revision ||
		binding.accountVerifier == r.Password || binding.accountVerifier == r.Governor[g].Password {
		return ""
	}
	return binding.revision
}
