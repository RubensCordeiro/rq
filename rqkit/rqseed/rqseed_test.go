package rqseed_test

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/rqseed"
)

type checks map[string]func(t *rqkit.T)

func run(t *testing.T, env map[string]string, ids []string, c checks) (int, results.Part) {
	t.Helper()
	var reqs []rqkit.Requirement
	for _, id := range ids {
		reqs = append(reqs, rqkit.Requirement{ID: id, Title: id, Check: c[id]})
	}
	dir := t.TempDir()
	full := map[string]string{"RQ_STAGES": "S1", "RQ_OUT": dir}
	for k, v := range env {
		full[k] = v
	}
	code := rqkit.Run(rqkit.Tester{
		Manifest: []byte("id: demo\nchallenge_version: 1.0.0\nkind: challenge\nstages:\n  - id: S1\n"),
		Stages:   []rqkit.Stage{{ID: "S1", Title: "One", Requirements: reqs}},
	}, full, nil)
	p, err := results.ReadPart(dir)
	if err != nil {
		t.Fatal(err)
	}
	return code, p
}

func draw[V any](t *testing.T, seed string, f func(t *rqkit.T) V) V {
	t.Helper()
	var got V
	code, p := run(t, map[string]string{"RQ_SEED": seed, "RQ_NONCE": "n1"}, []string{"S1.R1"}, checks{
		"S1.R1": func(t *rqkit.T) { got = f(t) },
	})
	if code != 0 {
		t.Fatalf("exit %d: %+v", code, p.Stages)
	}
	return got
}

func token(n int) func(*rqkit.T) string {
	return func(t *rqkit.T) string { return rqseed.Token(t, n) }
}

func TestSeedSameSeedAndRequirementGiveTheSameToken(t *testing.T) {
	for _, seed := range []string{"aaa", "bbb", "9f2c41d07a"} {
		a, b := draw(t, seed, token(12)), draw(t, seed, token(12))
		if a != b {
			t.Errorf("seed %q: %q then %q", seed, a, b)
		}
		if !regexp.MustCompile(`^[0-9a-f]{12}$`).MatchString(a) {
			t.Errorf("seed %q: %q is not 12 lower-case hex characters", seed, a)
		}
	}
}

func TestSeedDifferentSeedsGiveDifferentTokens(t *testing.T) {
	a, b := draw(t, "aaa", token(12)), draw(t, "bbb", token(12))
	if a == b {
		t.Fatalf("both seeds gave %q", a)
	}
}

func TestSeedWordsReturnsTheAskedNumberOfWordsFromTheList(t *testing.T) {
	raw, err := os.ReadFile("words.txt")
	if err != nil {
		t.Fatal(err)
	}
	list := strings.Fields(string(raw))
	if len(list) < 256 {
		t.Fatalf("the list has %d words, want at least 256", len(list))
	}
	if !slices.IsSorted(list) || len(slices.Compact(slices.Clone(list))) != len(list) {
		t.Fatal("the list is not sorted and unique")
	}
	short := regexp.MustCompile(`^[a-z]{3,7}$`)
	for _, w := range list {
		if !short.MatchString(w) {
			t.Errorf("%q is not a short lower-case word", w)
		}
	}
	words := func(t *rqkit.T) []string { return rqseed.Words(t, 500) }
	got := draw(t, "aaa", words)
	if len(got) != 500 {
		t.Fatalf("got %d words, want 500", len(got))
	}
	for _, w := range got {
		if !slices.Contains(list, w) {
			t.Fatalf("%q is not in the list", w)
		}
	}
	if !slices.Equal(got, draw(t, "aaa", words)) {
		t.Fatal("the same seed gave other words")
	}
}

func TestSeedIntsStaysWithinLoAndHi(t *testing.T) {
	ints := func(t *rqkit.T) []int { return rqseed.Ints(t, 400, -3, 4) }
	got := draw(t, "aaa", ints)
	if len(got) != 400 {
		t.Fatalf("got %d numbers, want 400", len(got))
	}
	if lo, hi := slices.Min(got), slices.Max(got); lo != -3 || hi != 4 {
		t.Fatalf("range %d to %d, want -3 to 4 with both ends drawn", lo, hi)
	}
	if !slices.Equal(got, draw(t, "aaa", ints)) {
		t.Fatal("the same seed gave other numbers")
	}
}

func TestSeedPickDrawsOneItemTheSameWayForTheSameSeed(t *testing.T) {
	items := []string{"red", "green", "blue", "black"}
	picks := func(t *rqkit.T) (out []string) {
		for range 100 {
			out = append(out, rqseed.Pick(t, items))
		}
		return out
	}
	got := draw(t, "aaa", picks)
	for _, item := range items {
		if !slices.Contains(got, item) {
			t.Errorf("%q was never picked", item)
		}
	}
	for _, g := range got {
		if !slices.Contains(items, g) {
			t.Fatalf("%q is not one of the items", g)
		}
	}
	if !slices.Equal(got, draw(t, "aaa", picks)) {
		t.Fatal("the same seed gave other picks")
	}
}

func TestSeedShuffleReordersACopyTheSameWayForTheSameSeed(t *testing.T) {
	items := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	original := slices.Clone(items)
	shuffle := func(t *rqkit.T) []int { return rqseed.Shuffle(t, items) }
	got := draw(t, "aaa", shuffle)
	if !slices.Equal(items, original) {
		t.Fatalf("the caller's slice changed: %v", items)
	}
	if slices.Equal(got, original) {
		t.Fatal("nothing moved")
	}
	if sorted := slices.Sorted(slices.Values(got)); !slices.Equal(sorted, original) {
		t.Fatalf("items were lost or added: %v", got)
	}
	if !slices.Equal(got, draw(t, "aaa", shuffle)) {
		t.Fatal("the same seed gave another order")
	}
}

func TestSeedAndNonceReturnTheRunsValues(t *testing.T) {
	var seed, nonce string
	code, _ := run(t, map[string]string{"RQ_SEED": "s-123", "RQ_NONCE": "n-456"}, []string{"S1.R1"}, checks{
		"S1.R1": func(t *rqkit.T) { seed, nonce = t.Seed(), t.Nonce() },
	})
	if code != 0 || seed != "s-123" || nonce != "n-456" {
		t.Fatalf("exit %d, seed %q, nonce %q", code, seed, nonce)
	}
}

func TestSeedMissingFromTheEnvironmentEndsTheRunAsError(t *testing.T) {
	cases := map[string]struct {
		env  map[string]string
		call func(t *rqkit.T)
	}{
		"Seed without RQ_SEED":   {map[string]string{"RQ_NONCE": "n1"}, func(t *rqkit.T) { t.Seed() }},
		"Token without RQ_SEED":  {map[string]string{"RQ_NONCE": "n1"}, func(t *rqkit.T) { rqseed.Token(t, 8) }},
		"Nonce without RQ_NONCE": {map[string]string{"RQ_SEED": "aaa"}, func(t *rqkit.T) { t.Nonce() }},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			after := false
			code, p := run(t, c.env, []string{"S1.R1"}, checks{
				"S1.R1": func(t *rqkit.T) { c.call(t); after = true },
			})
			if code != 2 || p.Status != results.Error || after {
				t.Fatalf("exit %d, status %q, check went on: %v", code, p.Status, after)
			}
		})
	}
}

func everything(t *rqkit.T) []string {
	numbers := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	return []string{
		rqseed.Token(t, 16),
		strings.Join(rqseed.Words(t, 4), " "),
		fmt.Sprint(rqseed.Ints(t, 4, 0, 1_000_000)),
		fmt.Sprint(rqseed.Pick(t, strings.Fields(strings.Repeat("a b c d e f g h ", 4))), rqseed.Ints(t, 1, 0, 1_000_000)),
		fmt.Sprint(rqseed.Shuffle(t, numbers)),
	}
}

func TestSeedAddingARequirementDoesNotShiftAnotherOnesValues(t *testing.T) {
	collect := func(ids ...string) map[string][]string {
		got := map[string][]string{}
		c := checks{}
		for _, id := range ids {
			c[id] = func(t *rqkit.T) { got[id] = everything(t) }
		}
		if code, p := run(t, map[string]string{"RQ_SEED": "aaa", "RQ_NONCE": "n1"}, ids, c); code != 0 {
			t.Fatalf("exit %d: %+v", code, p.Stages)
		}
		return got
	}
	before := collect("S1.R1", "S1.R2")
	after := collect("S1.R3", "S1.R1", "S1.R2")
	for _, id := range []string{"S1.R1", "S1.R2"} {
		if !slices.Equal(before[id], after[id]) {
			t.Errorf("%s shifted: %q then %q", id, before[id], after[id])
		}
	}
	if slices.Equal(before["S1.R1"], before["S1.R2"]) {
		t.Error("two Requirements drew the same data")
	}
}

func TestSeedPairsOfDifferentSeedsGiveDifferentData(t *testing.T) {
	calls := map[string]func(*rqkit.T) string{
		"Token":   token(16),
		"Words":   func(t *rqkit.T) string { return strings.Join(rqseed.Words(t, 4), " ") },
		"Ints":    func(t *rqkit.T) string { return fmt.Sprint(rqseed.Ints(t, 4, 0, 1_000_000)) },
		"Shuffle": func(t *rqkit.T) string { return fmt.Sprint(rqseed.Shuffle(t, []rune("abcdefghijklmnop"))) },
		"Pick": func(t *rqkit.T) string {
			items := make([]int, 1_000_000)
			for i := range items {
				items[i] = i
			}
			return fmt.Sprint(rqseed.Pick(t, items))
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			for i := range 100 {
				a, b := fmt.Sprintf("seed-%d-a", i), fmt.Sprintf("seed-%d-b", i)
				if x, y := draw(t, a, call), draw(t, b, call); x == y {
					t.Errorf("seeds %q and %q both gave %q", a, b, x)
				}
			}
		})
	}
}

func TestSeedHelpersWriteNothingToPartJSONExceptThroughDetail(t *testing.T) {
	var drawn []string
	code, p := run(t, map[string]string{"RQ_SEED": "seed-7f3a9c", "RQ_NONCE": "n1"}, []string{"S1.R1", "S1.R2"}, checks{
		"S1.R1": func(t *rqkit.T) {
			drawn = []string{t.Seed(), rqseed.Token(t, 16)}
			drawn = append(drawn, rqseed.Words(t, 3)...)
		},
		"S1.R2": func(t *rqkit.T) { t.Detail("token %s", rqseed.Token(t, 16)) },
	})
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	stages, err := json.Marshal(p.Stages)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range drawn {
		if strings.Contains(string(stages), v) {
			t.Errorf("%q is in part.json: %s", v, stages)
		}
	}
	if d := p.Stages[0].Requirements[1].Detail; len(d) != 1 || !strings.HasPrefix(d[0], "token ") {
		t.Fatalf("detail: %v", d)
	}
}
