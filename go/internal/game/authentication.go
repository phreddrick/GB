package game

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"github.com/phreddrick/GB/go/internal/browseraccount"
	"github.com/phreddrick/GB/go/internal/engine"
	"github.com/phreddrick/GB/go/internal/model"
	gbnet "github.com/phreddrick/GB/go/internal/net"
	"golang.org/x/crypto/bcrypt"
)

// Public dummy encoding: never an account credential. Denied well-formed
// identities still perform two default-cost bcrypt checks, avoiding the simple
// zero-work race-name oracle. Variable legacy costs/rate limits remain CR-20.
const dummyBcrypt = "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"

func deniedCredentials(racePassword, governorPassword string) (gbnet.AuthResult, error) {
	_ = bcrypt.CompareHashAndPassword([]byte(dummyBcrypt), []byte(racePassword))
	_ = bcrypt.CompareHashAndPassword([]byte(dummyBcrypt), []byte(governorPassword))
	return gbnet.AuthResult{}, nil
}

var ErrSessionRevoked = engine.ErrSessionRevoked

// AuthenticateDual verifies both credentials separately on the existing actor.
// Credential errors share one result; history corruption never becomes legacy.
func (s *State) AuthenticateDual(ctx context.Context, name, racePassword, governorPassword string, governor int) (gbnet.AuthResult, error) {
	return call(s, ctx, opAuthenticate, func() (gbnet.AuthResult, error) {
		return s.checkCredentials(name, racePassword, governorPassword, governor, true)
	})
}
func (s *State) checkCredentials(name, racePassword, governorPassword string, governor int, dual bool) (gbnet.AuthResult, error) {
	if racePassword == "" || len(racePassword) > 72 || strings.ContainsAny(racePassword, "\x00\r\n") || dual && (governorPassword == "" || len(governorPassword) > 72 || strings.ContainsAny(governorPassword, "\x00\r\n")) {
		return gbnet.AuthResult{}, nil
	}
	for _, race := range s.races {
		if race == nil || !strings.EqualFold(race.Name, name) {
			continue
		}
		if race.Dissolved || governor < 0 || governor >= len(race.Governor) || governor > int(race.Governors) || !race.Governor[governor].Active {
			return deniedCredentials(racePassword, governorPassword)
		}
		required, e := s.store.EnrollmentRequiresDual(race.PlayerNum)
		if e != nil {
			return gbnet.AuthResult{}, errors.New("authentication authority unavailable")
		}
		if required && (!dual || racePassword == governorPassword) {
			return deniedCredentials(racePassword, governorPassword)
		}
		gov := race.Governor[governor]
		if dual && governorPassword == "" || !dual && governor > 0 && gov.Password == "" {
			return deniedCredentials(racePassword, governorPassword)
		}
		raceOK := bcrypt.CompareHashAndPassword([]byte(race.Password), []byte(racePassword)) == nil
		supplied := governorPassword
		if !dual {
			supplied = racePassword
		}
		govHash := gov.Password
		// Safe historical governor0 compatibility only; new placements always require
		// an independent stored governor hash, including when records are damaged.
		if govHash == "" && governor == 0 && !required {
			govHash = race.Password
		}
		governorOK := bcrypt.CompareHashAndPassword([]byte(govHash), []byte(supplied)) == nil
		if !raceOK || !governorOK {
			return gbnet.AuthResult{}, nil
		}
		revision := authRevision(race, governor, required)
		s.initializeLoginScope(race, governor)
		return gbnet.AuthResult{OK: true, PlayerNum: race.PlayerNum, God: race.God, Revision: revision}, nil
	}
	return deniedCredentials(racePassword, governorPassword)
}
func authRevision(r *model.Race, gov int, dual bool) string {
	raw, _ := json.Marshal(struct {
		Player, Governor                    int
		RaceHash, GovernorHash              string
		God, Guest, Dissolved, Active, Dual bool
		Governors                           int8
	}{r.PlayerNum, gov, r.Password, r.Governor[gov].Password, r.God, r.Guest, r.Dissolved, r.Governor[gov].Active, dual, r.Governors})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func (s *State) validSession(ident gbnet.Identity) bool {
	if s.draining.Load() || ident.ExpiresAt <= s.now().Unix() {
		return false
	}
	g := ident.Governor
	race := s.commandPrincipal(ident.PlayerNum, g)
	if race == nil || race.God != ident.God {
		return false
	}
	dual, e := s.store.EnrollmentRequiresDual(ident.PlayerNum)
	if e != nil {
		return false
	}
	revision := authRevision(race, g, dual)
	if subtle.ConstantTimeCompare([]byte(ident.Revision), []byte(revision)) == 1 {
		return true
	}
	bound := s.browserAccounts.BoundRevision(s.accountWorld, race, g, revision)
	return bound != "" && subtle.ConstantTimeCompare([]byte(ident.Revision), []byte(bound)) == 1
}
func (s *State) ValidateSession(ctx context.Context, ident gbnet.Identity) (bool, error) {
	return call(s, ctx, opAuthenticate, func() (bool, error) { return s.validSession(ident), nil })
}

// BrowserMembership is called only after the private transport verifies an
// independent account password. No player or governor comes from the client.
func (s *State) BrowserMembership(ctx context.Context, accountID string) (gbnet.AuthResult, error) {
	return call(s, ctx, opAuthenticate, func() (gbnet.AuthResult, error) {
		m, ok := s.browserAccounts.Membership(accountID, s.accountWorld)
		if !ok {
			return gbnet.AuthResult{}, nil
		}
		race := s.commandPrincipal(m.Player, m.Governor)
		if race == nil {
			return gbnet.AuthResult{}, nil
		}
		dual, err := s.store.EnrollmentRequiresDual(m.Player)
		if err != nil {
			return gbnet.AuthResult{}, errors.New("authentication authority unavailable")
		}
		revision := s.browserAccounts.BoundRevision(s.accountWorld, race, m.Governor, authRevision(race, m.Governor, dual))
		if revision == "" {
			return gbnet.AuthResult{}, nil
		}
		s.initializeLoginScope(race, m.Governor)
		return gbnet.AuthResult{OK: true, PlayerNum: m.Player, Governor: m.Governor, Revision: revision}, nil
	})
}

// ReviewMembership resolves an administrator's exact claim at one actor boundary.
func (s *State) ReviewMembership(ctx context.Context, t browseraccount.Target) (*browseraccount.Membership, error) {
	return call(s, ctx, opAuthenticate, func() (*browseraccount.Membership, error) {
		if !t.Valid() || t.Intent != "link" || t.GameID != s.accountWorld || s.draining.Load() || s.Mode() != ModeServing {
			return nil, browseraccount.ErrConflict
		}
		race := s.commandPrincipal(t.Player, t.Governor)
		if race == nil || race.God || race.Guest || race.Name != t.Race {
			return nil, browseraccount.ErrConflict
		}
		dual, e := s.store.EnrollmentRequiresDual(t.Player)
		if e != nil {
			return nil, e
		}
		return &browseraccount.Membership{GameID: t.GameID, Player: t.Player, Race: t.Race, Governor: t.Governor, GovernorName: race.Governor[t.Governor].Name, CredentialRevision: authRevision(race, t.Governor, dual)}, nil
	})
}

// WelcomeSession verifies and reads the welcome data at one actor admission.
func (s *State) WelcomeSession(ctx context.Context, ident gbnet.Identity) (string, error) {
	return call(s, ctx, opWelcome, func() (string, error) {
		if !s.validSession(ident) {
			return "", ErrSessionRevoked
		}
		return s.welcomeLine(ident.PlayerNum), nil
	})
}

func (s *State) welcomeLine(player int) string {
	return "\nWelcome back, " + s.races[player-1].Name + ".\n"
}

func (s *State) initializeLoginScope(r *model.Race, g int) {
	if s.dirs[r.PlayerNum-1][g].Prompt != "" {
		return
	}
	gov := r.Governor[g]
	dir := model.Directory{}
	if int(gov.DefSystem) < len(s.stars) && s.stars[gov.DefSystem] != nil && (gov.DefLevel == model.LevelStar || gov.DefLevel == model.LevelPlan && s.planets[gov.DefSystem][gov.DefPlanetNum] != nil) {
		dir.Level = gov.DefLevel
		dir.StarNum = gov.DefSystem
		dir.PlanetNum = gov.DefPlanetNum
	}
	s.dirs[r.PlayerNum-1][g] = dir
	s.dirs[r.PlayerNum-1][g].Prompt = s.buildPrompt(r.PlayerNum, g)
}

// revokeSessions runs on the actor, before subsequent output delivery. It never
// calls the public actor API recursively.
func (s *State) revokeSessions() {
	if registry, ok := s.registry.(interface {
		RevalidateSessions(func(gbnet.Identity) bool)
	}); ok {
		registry.RevalidateSessions(s.validSession)
	}
}
