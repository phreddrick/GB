package game

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/browserapi"
	"github.com/phreddrick/GB/go/internal/engine"
	"github.com/phreddrick/GB/go/internal/model"
	gbnet "github.com/phreddrick/GB/go/internal/net"
)

func TestBrowserShipTypeHelpCatalog(t *testing.T) {
	f := newEnrollmentActor(t)
	god := enrollActor(t, f, actorEnrollmentRequest("operator")).Placement
	player := enrollActor(t, f, actorEnrollmentRequest("account-2")).Placement
	ctx := ctxT(t, 30*time.Second)
	login := func(name string, player int, god bool) gbnet.Identity {
		t.Helper()
		auth, err := f.state.AuthenticateDual(ctx, name, "fixture-r", "fixture-g", 0)
		if err != nil || !auth.OK {
			t.Fatal("fixture login:", err)
		}
		return gbnet.Identity{PlayerNum: player, Revision: auth.Revision, ExpiresAt: time.Now().Add(time.Hour).Unix(), God: god}
	}
	id := login("account-2 species", player.Player, false)
	godID := login("operator species", god.Player, true)
	onEnrollmentActor(t, f, func() {
		race := f.state.races[player.Player-1]
		race.Tech, race.Pods = 0, false
		for _, kind := range []model.ShipType{model.StypePod, model.OtypeVN, model.OtypeTransDev, model.OtypeTerra} {
			var reason string
			if canBuildThis(kind, race, &reason) {
				t.Errorf("fixture could build type %c", model.ShipLetters[kind])
			}
		}
		f.state.dirs[player.Player-1][0].Level = model.LevelUniv
	})
	before := actorEnrollmentSnapshot(t, f)
	durable := enrollmentDBSnapshot(t, f)
	help, err := f.state.BrowserHelp(ctx, id, browserapi.ShipTypesTopic)
	if err != nil || help.Topic != nil || help.Commands == nil || len(help.Commands) != 0 {
		t.Fatalf("unexpected help reply: %+v, %v", help, err)
	}
	// Table order with the God-only and unprogrammed entries removed. The
	// enrollment capital and automatically made waste container are buildable.
	const wantLetters = `psXDBICdfeHSOct+M=\aghv@w:GFT[^PqKYWJ&RbL`
	var letters strings.Builder
	byLetter := map[string]engine.ShipTypeHelp{}
	for _, entry := range help.ShipTypes {
		if len(entry.Letter) != 1 {
			t.Fatalf("invalid catalog letter: %q", entry.Letter)
		}
		letters.WriteString(entry.Letter)
		i := bytes.IndexByte(model.ShipLetters[:], entry.Letter[0])
		if i < 0 || entry.Name != model.ShipNames[i] || len(entry.Details) == 0 || len(entry.Details) > 512 {
			t.Errorf("invalid canonical entry: %+v", entry)
		}
		if _, exists := byLetter[entry.Letter]; exists {
			t.Errorf("duplicate letter %q", entry.Letter)
		}
		byLetter[entry.Letter] = entry
	}
	if letters.String() != wantLetters {
		t.Fatalf("catalog letters = %q, want %q", letters.String(), wantLetters)
	}
	for letter, fragment := range map[string]string{
		"T": "clears the sector's population", "t": "fuel in gas giant orbit",
		"D": "largest standard gun battery", "d": "less armor", "C": "warship", "c": "freighter",
		"p": "metamorphic", "v": "descendants to race number 1", "[": "AVPM discovery",
		"@": "designated capital", "w": "removes toxins", "P": "divert arriving",
		"&": "missiles and mines", "G": "no separate automatic", "\\": "Ground Telescope",
	} {
		if !strings.Contains(byLetter[letter].Details, fragment) {
			t.Errorf("missing role for %q: %q", letter, byLetter[letter].Details)
		}
	}
	privileged, err := f.state.BrowserHelp(ctx, godID, browserapi.ShipTypesTopic)
	if err != nil || !reflect.DeepEqual(privileged, help) {
		t.Fatal("catalog varies by player authority:", err)
	}
	for _, name := range []string{"", "examine"} {
		reply, err := f.state.BrowserHelp(ctx, id, name)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(reply)
		if err != nil || bytes.Contains(raw, []byte("ship_types")) {
			t.Fatalf("existing Help shape changed for %q", name)
		}
	}
	if actorEnrollmentSnapshot(t, f) != before || enrollmentDBSnapshot(t, f) != durable {
		t.Fatal("Help changed the actor or durable world")
	}

	stale := id
	stale.Revision = "stale"
	if _, err := f.state.BrowserHelp(ctx, stale, browserapi.ShipTypesTopic); !errors.Is(err, ErrSessionRevoked) {
		t.Fatal("stale session:", err)
	}
	onEnrollmentActor(t, f, func() { f.state.setMode(ModeQuiesced) })
	if _, err := f.state.BrowserHelp(ctx, id, browserapi.ShipTypesTopic); !errors.Is(err, ErrNotServing) {
		t.Fatal("quiesced engine:", err)
	}
}
