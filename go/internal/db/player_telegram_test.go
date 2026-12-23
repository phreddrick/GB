package db

import (
	"errors"
	"math"
	"testing"

	bolt "go.etcd.io/bbolt"
)

func TestPlayerTelegramBatchStorage(t *testing.T) {
	s, _, _ := fixtureStore(t)
	if err := s.PushTelegram(2, 0, "old mail"); err != nil {
		t.Fatal(err)
	}
	mail := []TelegramEntry{{2, 0, "new mail"}, {2, 1, "new mail"}}
	// The existing reader and global sequence must survive a late rejection,
	// even when an earlier put in the transaction touched a nonempty inbox.
	mail[1].Governor = -1
	if result, err := s.PushPlayerTelegrams(mail); result != CommandNotCommitted || err == nil {
		t.Fatalf("invalid second address: %s, %v", result, err)
	}
	mail[1].Governor = 1
	s.SetWriteFence(true)
	result, err := s.PushPlayerTelegrams(mail)
	s.SetWriteFence(false)
	if result != CommandNotCommitted || !errors.Is(err, ErrWriteFenced) {
		t.Fatalf("write fence: %s, %v", result, err)
	}
	if result, err = s.PushPlayerTelegrams(mail); result != CommandCommitted || err != nil {
		t.Fatalf("manual retry: %s, %v", result, err)
	}
	if err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketTelegrams)
		if b.Sequence() != 3 || string(b.Get(TelegramKeyPG(2, 0, 1))) != "old mail" ||
			string(b.Get(TelegramKeyPG(2, 0, 2))) != "new mail" || string(b.Get(TelegramKeyPG(2, 1, 3))) != "new mail" {
			return errors.New("existing mail, recipient keys or rolled-back sequence changed")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, seq := range []uint64{0, math.MaxUint64 - 1} {
		if err := s.db.Update(func(tx *bolt.Tx) error { return tx.Bucket(BucketTelegrams).SetSequence(seq) }); err != nil {
			t.Fatal(err)
		}
		if result, err := s.PushPlayerTelegrams(mail); result != CommandNotCommitted || err == nil {
			t.Fatalf("collision or sequence wrap at %d: %s, %v", seq, result, err)
		}
	}
}

// Either adapter can taint the shared store. Subsequent attempts through both
// adapters must stop before changing a row or allocating another inbox key.
func TestPlayerTelegramSharedUncertaintyFence(t *testing.T) {
	for _, stage := range []string{"command.commit-error", "player-telegram.commit-error"} {
		t.Run(stage, func(t *testing.T) {
			s, _, records := commandFixture(t)
			mail := []TelegramEntry{{2, 0, "fixture"}}
			s.SetMetaFault(func(op string) error {
				if op == stage {
					panic("lost acknowledgment")
				}
				return nil
			})
			var outcome CommandOutcome
			var err error
			if stage == "command.commit-error" {
				outcome, err = s.CommitCommandRecords(records)
			} else {
				outcome, err = s.PushPlayerTelegrams(mail)
			}
			assertCommandError(t, outcome, err, CommandIO, CommandUncertain)
			if !s.CommandWriteUncertain() {
				t.Fatal("store handle still admits durable commands")
			}
			before := enrollmentSnapshot(t, s)
			s.SetMetaFault(nil)
			outcome, err = s.PushPlayerTelegrams(mail)
			assertCommandError(t, outcome, err, CommandIO, CommandUncertain)
			outcome, err = s.CommitCommandRecords(records)
			assertCommandError(t, outcome, err, CommandIO, CommandUncertain)
			if before != enrollmentSnapshot(t, s) {
				t.Fatal("fenced store changed")
			}
		})
	}
}
