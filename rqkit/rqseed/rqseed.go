package rqseed

import (
	_ "embed"
	"slices"
	"strings"

	"github.com/RubensCordeiro/rq/rqkit"
)

const hexDigits = "0123456789abcdef"

//go:embed words.txt
var wordsFile string

var words = strings.Fields(wordsFile)

func Token(t *rqkit.T, n int) string {
	r := t.Rand()
	b := make([]byte, n)
	for i := range b {
		b[i] = hexDigits[r.IntN(len(hexDigits))]
	}
	return string(b)
}

func Words(t *rqkit.T, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = Pick(t, words)
	}
	return out
}

func Ints(t *rqkit.T, n, lo, hi int) []int {
	r := t.Rand()
	out := make([]int, n)
	for i := range out {
		out[i] = lo + r.IntN(hi-lo+1)
	}
	return out
}

func Pick[V any](t *rqkit.T, items []V) V {
	return items[t.Rand().IntN(len(items))]
}

func Shuffle[V any](t *rqkit.T, items []V) []V {
	out := slices.Clone(items)
	t.Rand().Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out
}
