package db

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
)

func TestCivilianLossRetention(t *testing.T) {
	s, _, c := fixtureStore(t)
	c.CivilianLosses.Groups = []CivilianLossGroup{{LossLocation: LossLocation{Cause: "nova", Player: 1}, LossCounts: LossCounts{Events: 1, Control: 1, Civilians: 15}}}
	if _, err := s.CommitWorld(c); err != nil {
		t.Fatal(err)
	}
	key := CivilianLossKey(1)
	get := func() []byte {
		t.Helper()
		raw, err := s.GetMeta(key)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	original := get()
	c.CivilianLosses = CivilianLosses{}
	// A quiet update writes a coverage record, but ages the original only when
	// this slot is due. Failed replacement must keep the old record.
	c.Schedule.NumUpdates = civilianLossUpdates
	if _, err := s.CommitWorld(c); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(get(), original) {
		t.Fatal("history aged early")
	}
	c.Schedule.NumUpdates++
	if !bytes.Equal(key, CivilianLossKey(c.Schedule.NumUpdates)) {
		t.Fatal("slot did not wrap")
	}
	s.SetCommitFault(func(stage string) error {
		if stage == "after-write" {
			return errors.New("rollback after slot replacement")
		}
		return nil
	})
	if _, err := s.CommitWorld(c); err == nil {
		t.Fatal("fault missed")
	}
	if !bytes.Equal(get(), original) {
		t.Fatal("failed replacement erased old history")
	}
	s.SetCommitFault(nil)
	rec, err := s.CommitWorld(c)
	if err != nil {
		t.Fatal(err)
	}
	var history CivilianLossRecord
	if err := json.Unmarshal(get(), &history); err != nil {
		t.Fatal(err)
	}
	if history.Turn != civilianLossUpdates+1 || history.CommitSeq != rec.CommitSeq || len(history.Groups) != 0 || history.Omitted.Events != 0 {
		t.Fatalf("unexpected replacement %+v", history)
	}
}
