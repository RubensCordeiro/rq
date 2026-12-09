package core

import (
	"fmt"
	"math/rand/v2"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/RubensCordeiro/rq/rqkit/results"
)

const (
	maxDetailLines = 20
	maxDetailChars = 200
)

type P map[string]any

type Message interface {
	Code() string
	Entry() results.CatalogEntry
}

type Requirement struct {
	ID    string
	Title string
	Check func(t *T)
}

type Stage struct {
	ID           string
	Title        string
	Requirements []Requirement
}

type Config struct {
	Stages         []Stage
	Env            map[string]string
	RenderFallback Message
}

type runEnv struct {
	stages []string
	seed   string
	nonce  string
	out    string
}

func readEnv(env map[string]string) runEnv {
	return runEnv{
		stages: splitIDs(env["RQ_STAGES"]),
		seed:   env["RQ_SEED"],
		nonce:  env["RQ_NONCE"],
		out:    env["RQ_OUT"],
	}
}

var severity = map[results.Status]int{results.Pass: 0, results.Fail: 1, results.Error: 2}

type outcome struct {
	status  results.Status
	msg     Message
	params  P
	stopped bool
}

type T struct {
	id      string
	seed    string
	rng     *rand.Rand
	detail  []string
	outcome outcome
}

type stop struct{}

func (t *T) ID() string { return t.id }

func (t *T) Fail(m Message, p P) {
	t.end(results.Fail, m, p)
}

func (t *T) Error(m Message, p P) {
	t.end(results.Error, m, p)
}

func (t *T) Check(ok bool, m Message, p P) {
	if !ok {
		t.Fail(m, p)
	}
}

func (t *T) end(s results.Status, m Message, p P) {
	t.outcome = outcome{status: s, msg: m, params: p}
	panic(stop{})
}

func (t *T) Detail(format string, args ...any) {
	if len(t.detail) >= maxDetailLines {
		return
	}
	line := fmt.Sprintf(format, args...)
	if utf8.RuneCountInString(line) > maxDetailChars {
		line = string([]rune(line)[:maxDetailChars])
	}
	t.detail = append(t.detail, line)
}

func (t *T) Logf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
}

func (t *T) Rand() *rand.Rand {
	if t.rng == nil {
		t.rng = NewRand(t.seed, t.id)
	}
	return t.rng
}

func Run(cfg Config) int {
	env := readEnv(cfg.Env)
	part := results.Part{
		Version:   1,
		Status:    results.Pass,
		Integrity: results.IntegrityOK,
		Stages:    []results.PartStage{},
		Meta: results.PartMeta{
			Seed:               env.seed,
			Nonce:              env.nonce,
			Images:             map[string]string{},
			Tools:              map[string]results.Tool{},
			Fakes:              []results.Fake{},
			MachineSpeedFactor: 1.0,
		},
	}
	start := time.Now()
	finish := func(s results.Status) int {
		part.Status = s
		part.Meta.DurationMs = time.Since(start).Milliseconds()
		if env.out == "" || results.WritePart(env.out, part) != nil {
			return 2
		}
		switch s {
		case results.Pass:
			return 0
		case results.Fail:
			return 1
		}
		return 2
	}

	ids := env.stages
	byID := map[string]Stage{}
	for _, s := range cfg.Stages {
		byID[s.ID] = s
	}
	if len(ids) == 0 {
		return finish(results.Error)
	}
	for _, id := range ids {
		if _, ok := byID[id]; !ok {
			return finish(results.Error)
		}
	}

	status := results.Pass
	for _, id := range ids {
		ps, st := runStage(cfg, env, byID[id])
		part.Stages = append(part.Stages, ps)
		status = worse(status, st)
		if st != results.Pass {
			break
		}
	}
	return finish(status)
}

func runStage(cfg Config, env runEnv, s Stage) (results.PartStage, results.Status) {
	ps := results.PartStage{ID: s.ID, Title: s.Title, Status: results.Pass, Requirements: []results.PartRequirement{}}
	for _, r := range s.Requirements {
		pr := runRequirement(cfg, env, r)
		ps.Requirements = append(ps.Requirements, pr)
		ps.Status = worse(ps.Status, pr.Status)
		if pr.Status == results.Error {
			break
		}
	}
	return ps, ps.Status
}

func worse(a, b results.Status) results.Status {
	if severity[b] > severity[a] {
		return b
	}
	return a
}

func runRequirement(cfg Config, env runEnv, r Requirement) results.PartRequirement {
	t := &T{id: r.ID, seed: env.seed}
	begin := time.Now()
	func() {
		defer func() {
			if v := recover(); v != nil {
				if _, ok := v.(stop); !ok {
					panic(v)
				}
			}
		}()
		r.Check(t)
	}()
	pr := results.PartRequirement{
		Requirement: results.Requirement{ID: r.ID, Status: results.Pass, DurationMs: time.Since(begin).Milliseconds()},
		Title:       r.Title,
		Detail:      t.detail,
	}
	if t.outcome.msg == nil {
		return pr
	}
	pr.Status = t.outcome.status
	apply(&pr, cfg, t.outcome.msg, t.outcome.params)
	return pr
}

func apply(pr *results.PartRequirement, cfg Config, m Message, p P) {
	text, err := render(m, p)
	if err != nil {
		pr.Status = results.Error
		m, p = cfg.RenderFallback, P{"req": pr.ID}
		text, err = render(m, p)
		if err != nil {
			text = err.Error()
		}
	}
	pr.Code = m.Code()
	pr.Params = map[string]any(p)
	pr.Message = text
	pr.Tip = m.Entry().Tip
}

func render(m Message, p P) (string, error) {
	c := results.Catalog{Messages: map[string]results.CatalogEntry{m.Code(): m.Entry()}}
	return results.Render(c, m.Code(), p, "en")
}

func splitIDs(s string) []string {
	var ids []string
	for _, id := range strings.Split(s, ",") {
		if id = strings.TrimSpace(id); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}
