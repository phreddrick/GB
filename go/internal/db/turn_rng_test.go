package db

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

func TestCR15CheckpointFormatAndContinuation(t *testing.T) {
	const initial = "636861636861383a0000000000000000"
	src := NewTurnRNG(27)
	encoded, err := EncodeTurnRNG(src)
	if err != nil || !strings.HasPrefix(encoded, initial) {
		t.Fatalf("initial checkpoint encoding %q, %v", encoded, err)
	}
	for n := range 1025 {
		_ = src.Uint64()
		// Check both sides of blocks and internal reseeds in the standard source.
		if n%31 != 0 && n%31 != 30 {
			continue
		}
		checkpoint, err := EncodeTurnRNG(src)
		if err != nil {
			t.Fatal(err)
		}
		restored, err := DecodeTurnRNG(checkpoint)
		if err != nil {
			t.Fatal(err)
		}
		if a, b := src.Uint64(), restored.Uint64(); a != b {
			t.Fatalf("checkpoint changed draw %d: %d vs %d", n, a, b)
		}
	}

	raw, err := hex.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	state := raw[:48]
	state[15] = 0xff
	sum := sha256.Sum256(state)
	invalidState := hex.EncodeToString(append(state, sum[:]...))
	for _, invalid := range []string{"", encoded[:len(encoded)-2], strings.ToUpper(encoded), encoded[:20] + "a0" + encoded[22:], invalidState} {
		if _, err := DecodeTurnRNG(invalid); err == nil {
			t.Fatalf("accepted corrupt RNG checkpoint %q", invalid)
		}
	}
}

func TestCR15DigestIncludesCheckpoint(t *testing.T) {
	store, _, _ := fixtureStore(t)
	old, err := store.WorldDigest()
	if err != nil {
		t.Fatal(err)
	}
	rec, err := store.GetCommitRecord()
	if err != nil {
		t.Fatal(err)
	}
	source, err := DecodeTurnRNG(rec.TurnRNG)
	if err != nil {
		t.Fatal(err)
	}
	_ = source.Uint64()
	rec.TurnRNG, err = EncodeTurnRNG(source)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutMeta(KeyCommit, raw); err != nil {
		t.Fatal(err)
	}
	changed, err := store.WorldDigest()
	if err != nil || old == changed {
		t.Fatalf("digest did not reflect a checkpoint-only change: %q -> %q, %v", old, changed, err)
	}
}
