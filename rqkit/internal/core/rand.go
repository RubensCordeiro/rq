package core

import (
	"crypto/sha256"
	"encoding/binary"
	"math/rand/v2"
)

func NewRand(seed, id string) *rand.Rand {
	sum := sha256.Sum256([]byte(seed + "\x00" + id))
	return rand.New(rand.NewPCG(binary.BigEndian.Uint64(sum[:8]), binary.BigEndian.Uint64(sum[8:16])))
}
