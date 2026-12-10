package probe

import (
	"crypto/sha256"
	"math/rand/v2"
	"slices"
	"time"
)

// ReferenceMs is Run on the author's laptop (Apple M4): the median of 10 calls.
const ReferenceMs = 78.5

const (
	hashRounds = 200
	sortSize   = 200_000
)

func Run() time.Duration {
	times := []time.Duration{once(), once(), once()}
	slices.Sort(times)
	return times[1]
}

func once() time.Duration {
	buf := make([]byte, 1<<20)
	rng := rand.New(rand.NewPCG(1, 2))
	nums := make([]int, sortSize)
	for i := range nums {
		nums[i] = rng.Int()
	}
	begin := time.Now()
	for range hashRounds {
		sum := sha256.Sum256(buf)
		copy(buf, sum[:])
	}
	slices.Sort(nums)
	return time.Since(begin)
}
