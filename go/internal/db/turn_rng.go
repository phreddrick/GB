package db

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math/rand/v2"
)

// NewTurnRNG derives the initial simulation stream independently of the
// generator used to build the universe. The seed mapping is part of schema v2.
func NewTurnRNG(seed int64) *rand.ChaCha8 {
	material := binary.BigEndian.AppendUint64([]byte("GB/turn/ChaCha8/v1:"), uint64(seed)) //nolint:gosec // encode the seed bits, including negative seed values
	return rand.NewChaCha8(sha256.Sum256(material))
}

// EncodeTurnRNG saves the standard library's ChaCha8 binary state with a
// checksum. The engine only takes Uint64-based draws, never byte reads.
func EncodeTurnRNG(source *rand.ChaCha8) (string, error) {
	if source == nil {
		return "", fmt.Errorf("missing turn RNG")
	}
	raw, err := source.MarshalBinary()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(append(raw, sum[:]...)), nil
}

// DecodeTurnRNG rejects an invalid checkpoint instead of reseeding. The
// checksum detects damage even when the changed bytes are a valid RNG state.
func DecodeTurnRNG(checkpoint string) (*rand.ChaCha8, error) {
	const stateSize = 48 // Go ChaCha8 binary format without an optional Read buffer
	if len(checkpoint) != 2*(stateSize+sha256.Size) {
		return nil, fmt.Errorf("missing or invalid turn RNG checkpoint length")
	}
	raw, err := hex.DecodeString(checkpoint)
	if err != nil || hex.EncodeToString(raw) != checkpoint {
		return nil, fmt.Errorf("invalid turn RNG checkpoint encoding")
	}
	state := raw[:stateSize]
	sum := sha256.Sum256(state)
	if !bytes.Equal(sum[:], raw[stateSize:]) {
		return nil, fmt.Errorf("turn RNG checkpoint checksum mismatch")
	}
	source := new(rand.ChaCha8)
	if err := source.UnmarshalBinary(state); err != nil {
		return nil, fmt.Errorf("invalid turn RNG state: %w", err)
	}
	return source, nil
}
