package core

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/RubensCordeiro/rq/rqkit/manifest"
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

const defaultGrace = 2 * time.Second

type Target int

const Player Target = 0

type Requirement struct {
	ID      string
	Title   string
	Timeout time.Duration
	Timing  bool
	Soft    bool
	Check   func(t *T)
}

type Stage struct {
	ID           string
	Title        string
	Budget       time.Duration
	Requirements []Requirement
}

type Builtins struct {
	Timeout           Message
	TesterTimeout     Message
	TesterPanic       Message
	ChannelUndeclared Message
	NotRunBudget      Message
	NotRunEarlier     Message
	NotRunMachine     Message
	NotRunIntegrity   Message
	MachineTooSlow    Message
}

type Config struct {
	Manifest   []byte
	Files      fs.FS
	Integrity  []Requirement
	Stages     []Stage
	AntiCheat  []Stage
	Extensions []Stage
	Messages   []Message
	Builtins   Builtins
	Env        map[string]string
	Args       []string
	Grace      time.Duration
}

type runEnv struct {
	stages   []string
	seed     string
	nonce    string
	out      string
	speed    float64
	speedErr error
}

func readEnv(env map[string]string) runEnv {
	speed, speedErr := speedFactor(env)
	return runEnv{
		stages:   splitIDs(env["RQ_STAGES"]),
		seed:     env["RQ_SEED"],
		nonce:    env["RQ_NONCE"],
		out:      env["RQ_OUT"],
		speed:    speed,
		speedErr: speedErr,
	}
}

var severity = map[results.Status]int{results.Pass: 0, results.Fail: 1, results.Error: 2}

type outcome struct {
	status results.Status
	msg    Message
	params P
}

type T struct {
	id       string
	rng      *rand.Rand
	ctx      context.Context
	manifest Manifest
	builtins Builtins
	files    fs.FS
	env      map[string]string
	limit    time.Duration
	speed    float64
	scope    *scope

	mu        sync.Mutex
	detail    []string
	outcome   outcome
	inPlayer  int
	abandoned bool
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
	t.setOutcome(s, m, p)
	panic(stop{})
}

func (t *T) setOutcome(s results.Status, m Message, p P) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.abandoned {
		t.outcome = outcome{status: s, msg: m, params: p}
	}
}

func (t *T) Context() context.Context { return t.ctx }

func Declare(t *T, channel string) {
	if !declared(t.manifest, channel) {
		t.Error(t.builtins.ChannelUndeclared, P{"channel": channel})
	}
}

func Enter(t *T, channel string, target Target) (leave func()) {
	Declare(t, channel)
	t.mu.Lock()
	t.inPlayer++
	t.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			t.mu.Lock()
			t.inPlayer--
			t.mu.Unlock()
		})
	}
}

func Env(t *T, key string) string { return t.env[key] }

func Files(t *T) fs.FS { return t.files }

type scope struct {
	mu     sync.Mutex
	values map[string]io.Closer
	order  []io.Closer
	facts  atomic.Pointer[factsMeta]
	fakes  []results.Fake
}

func (s *scope) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.order) - 1; i >= 0; i-- {
		_ = s.order[i].Close()
	}
}

func Shared[V io.Closer](t *T, key string, open func() V) V {
	s := t.scope
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.values[key]; ok {
		return v.(V)
	}
	v := open()
	s.values[key] = v
	s.order = append(s.order, v)
	return v
}

func FailTimeout(t *T) {
	t.Fail(t.builtins.Timeout, P{"limit": int(t.limit.Milliseconds())})
}

func ErrorPanic(t *T) {
	t.Error(t.builtins.TesterPanic, P{"req": t.id})
}

func (t *T) Detail(format string, args ...any) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.abandoned {
		return
	}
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
		t.rng = NewRand(t.Seed(), t.id)
	}
	return t.rng
}

func Run(cfg Config) int {
	env := readEnv(cfg.Env)
	m, err := parseManifest(cfg.Manifest)
	var problems []string
	if err != nil {
		problems = []string{err.Error()}
	} else {
		problems = checkTester(cfg, m)
	}
	sub := ""
	if len(cfg.Args) > 0 {
		sub = cfg.Args[0]
	}
	if len(problems) > 0 {
		for _, p := range problems {
			fmt.Fprintf(os.Stderr, "%s: %s\n", cfg.Builtins.TesterPanic.Code(), p)
		}
		if sub != "" {
			return 2
		}
		return writePart(env, m, results.Error, nil, 0)
	}
	switch sub {
	case "":
		return runStages(cfg, env, m)
	case "calibrate":
		return calibrate(env)
	case "describe":
		return printJSON(describe(cfg, m))
	case "catalog":
		return printJSON(catalogOf(cfg, m))
	}
	fmt.Fprintf(os.Stderr, "unknown subcommand %q: use calibrate, describe or catalog\n", sub)
	return 2
}

func newPart(env runEnv, m Manifest) results.Part {
	return results.Part{
		Version:          1,
		Challenge:        m.ID,
		ChallengeVersion: m.ChallengeVersion,
		Status:           results.Pass,
		Integrity:        results.IntegrityOK,
		Stages:           []results.PartStage{},
		Meta: results.PartMeta{
			Seed:               env.seed,
			Nonce:              env.nonce,
			Images:             map[string]string{},
			Tools:              map[string]results.Tool{},
			Fakes:              []results.Fake{},
			MachineSpeedFactor: env.speed,
		},
	}
}

func writePart(env runEnv, m Manifest, s results.Status, stages []results.PartStage, durationMs int64, fill ...func(*results.PartMeta)) int {
	part := newPart(env, m)
	for _, ps := range stages {
		switch {
		case ps.ID == results.IntegrityStageID:
			part.IntegrityChecks = append(part.IntegrityChecks, ps)
			if anyFailed(ps) {
				part.Integrity = results.IntegrityModified
			}
		case slices.Contains(m.AntiCheat, ps.ID):
			part.AntiCheat = append(part.AntiCheat, withoutHints(ps))
		case slices.ContainsFunc(m.Extensions, func(x manifest.Extension) bool { return x.ID == ps.ID }):
			part.Extensions = append(part.Extensions, ps)
		default:
			part.Stages = append(part.Stages, ps)
		}
	}
	part.Status = s
	part.Meta.DurationMs = durationMs
	for _, f := range fill {
		f(&part.Meta)
	}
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

func withoutHints(s results.PartStage) results.PartStage {
	s.Title = ""
	for i := range s.Requirements {
		s.Requirements[i].Title, s.Requirements[i].Tip, s.Requirements[i].Detail = "", "", nil
	}
	return s
}

func runStages(cfg Config, env runEnv, m Manifest) int {
	sc := &scope{values: map[string]io.Closer{}}
	defer sc.close()
	finish := func(s results.Status, stages []results.PartStage) int {
		return writePart(env, m, s, stages, checkTime(stages), sc.fillMeta)
	}

	if env.speedErr != nil {
		fmt.Fprintln(os.Stderr, env.speedErr)
		return finish(results.Error, nil)
	}

	ids := expandAntiCheat(env.stages, cfg.AntiCheat)
	byID := map[string]Stage{}
	for _, s := range slices.Concat(cfg.Stages, cfg.AntiCheat, cfg.Extensions) {
		byID[s.ID] = s
	}
	if len(ids) == 0 {
		return finish(results.Error, nil)
	}
	for _, id := range ids {
		if _, ok := byID[id]; !ok {
			return finish(results.Error, nil)
		}
	}
	if fault := runStartup(cfg, m, sc); fault != nil {
		return finish(results.Error, startupStages(cfg, byID[ids[0]], ids[1:], byID, fault))
	}

	status := results.Pass
	runLeft := runBudgetLeft(m, cfg.Env)
	var stages []results.PartStage
	if len(cfg.Integrity) > 0 {
		checks := Stage{ID: results.IntegrityStageID, Title: "Integrity checks", Requirements: cfg.Integrity}
		ps, st := runStage(cfg, env, m, sc, checks, &runLeft)
		stages = append(stages, ps)
		status = st
		if anyFailed(ps) {
			status = results.Fail
		}
		if st != results.Pass {
			why := cfg.Builtins.NotRunIntegrity
			if !anyFailed(ps) && st == results.Fail {
				why = cfg.Builtins.NotRunBudget
			}
			for _, id := range ids {
				stages = append(stages, skipped(cfg, byID[id], why))
			}
			return finish(status, stages)
		}
	}
	for _, id := range ids {
		ps, st := runStage(cfg, env, m, sc, byID[id], &runLeft)
		stages = append(stages, ps)
		status = worse(status, st)
		if st == results.Error || (st != results.Pass && runLeft > 0) {
			break
		}
	}
	return finish(status, stages)
}

func anyFailed(s results.PartStage) bool {
	return slices.ContainsFunc(s.Requirements, func(r results.PartRequirement) bool { return r.Status == results.Fail })
}

func skipped(cfg Config, s Stage, why Message) results.PartStage {
	ps := results.PartStage{ID: s.ID, Title: s.Title, Status: results.NotRun, Requirements: []results.PartRequirement{}}
	for _, r := range s.Requirements {
		pr := results.PartRequirement{Requirement: results.Requirement{ID: r.ID, Status: results.NotRun}, Title: r.Title}
		apply(&pr, cfg, why, nil)
		ps.Requirements = append(ps.Requirements, pr)
	}
	return ps
}

func expandAntiCheat(ids []string, antiCheat []Stage) []string {
	var out []string
	for _, id := range ids {
		if id != "AC" || len(antiCheat) == 0 {
			out = append(out, id)
			continue
		}
		for _, s := range antiCheat {
			out = append(out, s.ID)
		}
	}
	return out
}

func runStage(cfg Config, env runEnv, m Manifest, sc *scope, s Stage, runLeft *time.Duration) (results.PartStage, results.Status) {
	ps := results.PartStage{ID: s.ID, Title: s.Title, Status: results.Pass, Requirements: []results.PartRequirement{}}
	stageLeft := stageBudget(m, s)
	for _, r := range s.Requirements {
		if r.Timing && env.speed > maxSpeedFactor {
			pr := tooSlow(cfg, r)
			ps.Requirements = append(ps.Requirements, pr)
			ps.Status = worse(ps.Status, pr.Status)
			if pr.Status == results.Error {
				break
			}
			continue
		}
		left := min(stageLeft, *runLeft)
		if left <= 0 {
			ps.Requirements = append(ps.Requirements, notRun(cfg, r))
			ps.Status = worse(ps.Status, results.Fail)
			continue
		}
		begin := time.Now()
		timeout := timeoutOf(r)
		if r.Timing {
			timeout = scaled(timeout, env.speed)
		}
		pr := runRequirement(cfg, env, m, sc, r, min(timeout, left))
		used := time.Since(begin)
		stageLeft -= used
		*runLeft -= used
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

func runRequirement(cfg Config, env runEnv, m Manifest, sc *scope, r Requirement, limit time.Duration) results.PartRequirement {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	t := &T{id: r.ID, ctx: ctx, manifest: m, builtins: cfg.Builtins, files: cfg.Files, env: cfg.Env, limit: limit, speed: env.speed, scope: sc}
	begin := time.Now()
	grace := cfg.Grace
	if grace == 0 {
		grace = defaultGrace
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if _, ok := v.(stop); ok {
				return
			}
			fmt.Fprintf(os.Stderr, "panic in %s: %v\n%s", r.ID, v, debug.Stack())
			t.setOutcome(results.Error, cfg.Builtins.TesterPanic, P{"req": r.ID})
		}()
		r.Check(t)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		select {
		case <-done:
		default:
			t.expirePlayerWait(limit)
			cancel()
			select {
			case <-done:
			case <-time.After(grace):
				t.expireTesterWork()
			}
		}
	}
	pr := results.PartRequirement{
		Requirement: results.Requirement{ID: r.ID, Status: results.Pass, DurationMs: time.Since(begin).Milliseconds()},
		Title:       r.Title,
	}
	t.mu.Lock()
	t.abandoned = true
	out := t.outcome
	pr.Detail = append([]string(nil), t.detail...)
	t.mu.Unlock()
	if len(pr.Detail) == 0 {
		pr.Detail = nil
	}
	if out.msg == nil {
		return pr
	}
	pr.Status = out.status
	apply(&pr, cfg, out.msg, out.params)
	return pr
}

func (t *T) expirePlayerWait(limit time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.outcome.msg == nil && t.inPlayer > 0 {
		t.outcome = outcome{status: results.Fail, msg: t.builtins.Timeout, params: P{"limit": int(limit.Milliseconds())}}
	}
}

func (t *T) expireTesterWork() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.outcome.msg == nil {
		t.outcome = outcome{status: results.Error, msg: t.builtins.TesterTimeout, params: P{"req": t.id}}
	}
}

func apply(pr *results.PartRequirement, cfg Config, m Message, p P) {
	text, err := render(m, p)
	if err != nil {
		pr.Status = results.Error
		m, p = cfg.Builtins.TesterPanic, P{"req": pr.ID}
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
