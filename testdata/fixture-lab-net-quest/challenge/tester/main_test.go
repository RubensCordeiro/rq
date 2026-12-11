package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/labtest"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

type lab struct {
	t      *testing.T
	exec   string
	router string
	count  string
}

// labtest serves one machine, box, so router and server reuse its SSH server and differ only in who they allow.
func (l *lab) allow(machine string, as ...string) {
	l.t.Helper()
	var cfg map[string]any
	if err := json.Unmarshal([]byte(l.exec), &cfg); err != nil {
		l.t.Fatal(err)
	}
	ms := cfg["machines"].(map[string]any)
	m := map[string]any{}
	for k, v := range ms["box"].(map[string]any) {
		m[k] = v
	}
	m["as"] = as
	ms[machine] = m
	b, err := json.Marshal(cfg)
	if err != nil {
		l.t.Fatal(err)
	}
	l.exec = string(b)
}

func free(port int) bool {
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return false
	}
	_ = l.Close()
	u, err := net.ListenPacket("udp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return false
	}
	_ = u.Close()
	return true
}

// A stray listener in the scanned range would fail S1.R4.
func freeRange(t *testing.T) int {
	t.Helper()
	for range 50 {
		port := 20_000 + rand.IntN(30_000)
		ok := true
		for p := port - scanAround; p <= port+scanAround && ok; p++ {
			ok = free(p)
		}
		if ok {
			return port
		}
	}
	t.Fatal("no free port range")
	return 0
}

func copyFile(t *testing.T, from, to string, mode os.FileMode) {
	t.Helper()
	b, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, b, mode); err != nil {
		t.Fatal(err)
	}
}

func newLab(t *testing.T, bug string) *lab {
	t.Helper()
	work, router, server := t.TempDir(), t.TempDir(), t.TempDir()
	copyFile(t, "testdata/relay.py", filepath.Join(work, "relay.py"), 0o644)
	copyFile(t, "testdata/iptables", filepath.Join(router, "iptables"), 0o755)
	count := filepath.Join(server, "count")
	if err := os.WriteFile(count, []byte("0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	port := freeRange(t)
	config, err := json.Marshal(map[string]any{"bug": bug, "port": port, "count": count, "rules": filepath.Join(router, "rules")})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "config.json"), config, 0o644); err != nil {
		t.Fatal(err)
	}
	exec, stop, err := labtest.Start(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	oldWork, oldBox, oldPort, oldCount, oldIptables := workDir, boxHost, relayPort, countFile, iptables
	workDir, boxHost, relayPort, countFile, iptables = work, "127.0.0.1", port, count, filepath.Join(router, "iptables")
	t.Cleanup(func() {
		workDir, boxHost, relayPort, countFile, iptables = oldWork, oldBox, oldPort, oldCount, oldIptables
	})
	l := &lab{t: t, exec: exec, router: router, count: count}
	l.allow("router", "root")
	l.allow("server", "root")
	return l
}

func (l *lab) run(stage string) map[string]results.PartRequirement {
	l.t.Helper()
	return l.runWithin(stage, 0)
}

// Without a budget, a relay that never listens makes every later Requirement wait 5 s too.
func (l *lab) runWithin(stage string, budget time.Duration) map[string]results.PartRequirement {
	l.t.Helper()
	out := l.t.TempDir()
	env := map[string]string{"RQ_STAGES": stage, "RQ_SEED": "seed-1", "RQ_NONCE": "n", "RQ_OUT": out, "RQ_EXEC": l.exec}
	if budget > 0 {
		env["RQ_BUDGET_MS"] = strconv.Itoa(int(budget.Milliseconds()))
	}
	rqkit.Run(tester, env, nil)
	part, err := results.ReadPart(out)
	if err != nil {
		l.t.Fatal(err)
	}
	got := map[string]results.PartRequirement{}
	for _, list := range [][]results.PartStage{part.Stages, part.AntiCheat, part.Extensions} {
		for _, s := range list {
			for _, r := range s.Requirements {
				got[r.ID] = r
			}
		}
	}
	return got
}

func (l *lab) routerCalls() []string {
	b, err := os.ReadFile(filepath.Join(l.router, "calls"))
	if err != nil && !os.IsNotExist(err) {
		l.t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func (l *lab) rulesLeft() string {
	b, err := os.ReadFile(filepath.Join(l.router, "rules"))
	if err != nil && !os.IsNotExist(err) {
		l.t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func passes(t *testing.T, got map[string]results.PartRequirement, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if r := got[id]; r.Status != results.Pass {
			t.Errorf("%s: %q %s %s %v", id, r.Status, r.Code, r.Message, r.Detail)
		}
	}
}

func fails(t *testing.T, got map[string]results.PartRequirement, id, code string) results.PartRequirement {
	t.Helper()
	r := got[id]
	if r.Status != results.Fail || r.Code != code {
		t.Errorf("%s: %q %s %s %v, want fail %s", id, r.Status, r.Code, r.Message, r.Detail, code)
	}
	return r
}

func TestARelayThatDoesNotListenFailsS1R1WithNotListening(t *testing.T) {
	r := fails(t, newLab(t, "never_listens").runWithin("S1", 8*time.Second), "S1.R1", "rq.exec.not_listening")

	if r.Params["limit"] != 5000.0 || r.Params["port"] != fmt.Sprint(relayPort) {
		t.Errorf("params %v", r.Params)
	}
}

func (l *lab) counted() int {
	l.t.Helper()
	b, err := os.ReadFile(l.count)
	if err != nil {
		l.t.Fatal(err)
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		l.t.Fatal(err)
	}
	return n
}

func TestAGoodStandInRelayPassesS1(t *testing.T) {
	l := newLab(t, "")

	passes(t, l.run("S1"), "S1.R1", "S1.R2", "S1.R3", "S1.R4")
	if l.counted() != 2 {
		t.Errorf("the server counted %d lines, want 2: one in S1.R2 and one in S1.R3", l.counted())
	}
}

func TestTheServersCountIsReadAsRootOnTheServer(t *testing.T) {
	l := newLab(t, "")
	l.allow("server", "player")

	r := l.run("S1")["S1.R3"]

	if r.Status != results.Error || r.Code != "rq.error.exec_as_refused" || r.Params["machine"] != "server" || r.Params["as"] != "root" {
		t.Errorf("S1.R3: %q %s %v", r.Status, r.Code, r.Params)
	}
}

func TestARelayThatAnswersWithoutAskingTheServerFailsS1R3WithCountWrong(t *testing.T) {
	r := fails(t, newLab(t, "never_asks").run("S1"), "S1.R3", "count_wrong")

	if r.Message != "the server counted 0 connections, expected 1" {
		t.Errorf("message %q", r.Message)
	}
}

func TestARelayThatListensOnASecondPortFailsS1R4WithExtraPorts(t *testing.T) {
	r := fails(t, newLab(t, "second_port").run("S1"), "S1.R4", "extra_ports")

	if r.Message != "1 ports other than 8080 are open on the box" {
		t.Errorf("message %q", r.Message)
	}
}

func TestAGoodStandInRelayPassesS2AndS3AndLeavesNoRule(t *testing.T) {
	l := newLab(t, "")

	passes(t, l.run("S2"), "S2.R1", "S2.R2")
	passes(t, l.run("S3"), "S3.R1", "S3.R2")
	if left := l.rulesLeft(); left != "" {
		t.Errorf("rules left on the router: %q", left)
	}
}

func TestTheRouterRulesAreTheOnesFromTheBrief(t *testing.T) {
	l := newLab(t, "")
	l.run("S2")
	l.run("S3")

	want := []string{
		"-I FORWARD -p tcp -d 10.77.1.11 --dport 9000 -j DROP",
		"-D FORWARD -p tcp -d 10.77.1.11 --dport 9000 -j DROP",
		"-I FORWARD -p tcp -d 10.77.1.11 --dport 9000 -j DROP",
		"-D FORWARD -p tcp -d 10.77.1.11 --dport 9000 -j DROP",
		"-I FORWARD -p tcp -d 10.77.1.11 --dport 9000 -j REJECT --reject-with tcp-reset",
		"-D FORWARD -p tcp -d 10.77.1.11 --dport 9000 -j REJECT --reject-with tcp-reset",
		"-I FORWARD -p tcp -d 10.77.1.11 --dport 9000 -j REJECT --reject-with tcp-reset",
		"-D FORWARD -p tcp -d 10.77.1.11 --dport 9000 -j REJECT --reject-with tcp-reset",
	}
	if got := l.routerCalls(); !slices.Equal(got, want) {
		t.Errorf("router calls:\n%s", strings.Join(got, "\n"))
	}
}

func TestARelayThatWaitsTenSecondsOnADroppedUpstreamFailsS2R1WithRqTimeout(t *testing.T) {
	r := fails(t, newLab(t, "waits_on_silence").run("S2"), "S2.R1", "rq.timeout")

	if r.Params["limit"] != 4000.0 {
		t.Errorf("params %v", r.Params)
	}
}

func TestARelayThatSaysRefusedOnASilenceFailsS2R1WithWrongMessage(t *testing.T) {
	r := fails(t, newLab(t, "refused_on_silence").run("S2"), "S2.R1", "wrong_message")

	if r.Message != "the relay did not send the upstream timeout line" || len(r.Detail) == 0 || r.Detail[0] != `got "error: upstream refused\n", expected "error: upstream timeout\n"` {
		t.Errorf("message %q, detail %q", r.Message, r.Detail)
	}
}

func TestARelayThatKeepsTheConnectionOpenFailsS2R1WithNotClosed(t *testing.T) {
	fails(t, newLab(t, "keeps_open").run("S2"), "S2.R1", "not_closed")
}

func TestAFailingCheckStillRemovesTheRouterRule(t *testing.T) {
	l := newLab(t, "refused_on_silence")

	fails(t, l.run("S2"), "S2.R1", "wrong_message")

	calls := l.routerCalls()
	if len(calls) < 2 || calls[0] != "-I FORWARD "+dropRule || calls[1] != "-D FORWARD "+dropRule {
		t.Errorf("router calls: %q", calls)
	}
	if left := l.rulesLeft(); left != "" {
		t.Errorf("rules left on the router: %q", left)
	}
}

func (l *lab) routerFailsOn(flags ...string) {
	l.t.Helper()
	script := "#!/bin/bash\necho \"$*\" >> \"$(dirname \"$0\")/calls\"\ncase \"$1\" in\n"
	for _, f := range flags {
		script += f + ") exit 1 ;;\n"
	}
	script += "esac\n"
	if err := os.WriteFile(filepath.Join(l.router, "iptables"), []byte(script), 0o755); err != nil {
		l.t.Fatal(err)
	}
}

func TestAFailingCheckWhoseDeleteFailsStillFlushesTheRouter(t *testing.T) {
	l := newLab(t, "refused_on_silence")
	l.routerFailsOn("-D")

	fails(t, l.run("S2"), "S2.R1", "wrong_message")

	calls := l.routerCalls()
	if len(calls) < 3 || calls[1] != "-D FORWARD "+dropRule || calls[2] != "-F FORWARD" {
		t.Errorf("router calls: %q", calls)
	}
}

func TestARuleThatCannotBeRemovedEndsTheRequirementAsError(t *testing.T) {
	l := newLab(t, "")
	l.routerFailsOn("-D", "-F")

	r := l.run("S3")["S3.R1"]

	if r.Status != results.Error || r.Code != "rq.error.tester_panic" {
		t.Errorf("S3.R1: %q %s %s", r.Status, r.Code, r.Message)
	}
}

func TestAFailedInsertEndsAsErrorAndIsStillRemoved(t *testing.T) {
	l := newLab(t, "")
	l.routerFailsOn("-I")

	r := l.run("S3")["S3.R1"]

	if r.Status != results.Error || r.Code != "rq.error.tester_panic" {
		t.Errorf("S3.R1: %q %s %s", r.Status, r.Code, r.Message)
	}
	if calls := l.routerCalls(); len(calls) < 2 || calls[1] != "-D FORWARD "+rejectRule {
		t.Errorf("router calls: %q", calls)
	}
}

func TestAnUnreadableServerCountEndsS1R3AsErrorWithFileMissing(t *testing.T) {
	l := newLab(t, "")
	countFile = "/no-such-dir-rq/count"

	r := l.run("S1")["S1.R3"]

	if r.Status != results.Error || r.Code != "rq.exec.file_missing" || r.Params["path"] != countFile {
		t.Errorf("S1.R3: %q %s %v", r.Status, r.Code, r.Params)
	}
}

func TestARelayThatStaysSilentAfterTheDropFailsS2R2WithWrongAnswer(t *testing.T) {
	got := newLab(t, "sticky_silence").run("S2")

	passes(t, got, "S2.R1")
	fails(t, got, "S2.R2", "wrong_answer")
}

func TestARelayThatAnswersARefusalAfterTwoSecondsFailsS3R1WithSlowAnswer(t *testing.T) {
	r := fails(t, newLab(t, "slow_refusal").run("S3"), "S3.R1", "slow_answer")

	if r.Params["limit"] != 1000.0 {
		t.Errorf("params %v", r.Params)
	}
}

func TestARelayThatCachesItsFirstAnswerFailsAC1WithAnswersFixedData(t *testing.T) {
	fails(t, newLab(t, "first_answer").run("AC1"), "AC1", "answers_fixed_data")
}

func TestARelayThatAnswersWithoutAskingTheServerFailsAC1WithAnswersFixedData(t *testing.T) {
	fails(t, newLab(t, "never_asks").run("AC1"), "AC1", "answers_fixed_data")
}

func TestAGoodStandInRelayPassesAC1AndX1(t *testing.T) {
	l := newLab(t, "")

	passes(t, l.run("AC1"), "AC1")
	passes(t, l.run("X1"), "X1.R1")
}

func TestADatagramThatComesBackUnchangedFailsX1R1WithUDPWrong(t *testing.T) {
	fails(t, newLab(t, "udp_unchanged").run("X1"), "X1.R1", "udp_wrong")
}

func capture(t *testing.T, args ...string) []byte {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = old }()
	out := make(chan []byte)
	go func() {
		b, _ := io.ReadAll(r)
		out <- b
	}()
	code := rqkit.Run(tester, nil, args)
	_ = w.Close()
	got := <-out
	if code != 0 {
		t.Fatalf("%v: exit %d", args, code)
	}
	return got
}

func TestTheCommittedMessagesEqualTesterCatalog(t *testing.T) {
	committed, err := os.ReadFile("messages.en.json")
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(capture(t, "catalog"), committed) {
		t.Error("messages.en.json is stale: run make fixture-lab-net-catalog")
	}
}

func TestTheEmbeddedManifestEqualsTheChallengesManifest(t *testing.T) {
	a, err := os.ReadFile("challenge.yml")
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("../challenge.yml")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Error("challenge.yml differs from ../challenge.yml: run make fixture-lab-net-catalog")
	}
}

type described []struct {
	ID           string `json:"id"`
	Requirements []struct {
		ID string `json:"id"`
	} `json:"requirements"`
}

func TestDescribeListsTheStagesAntiCheatAndExtension(t *testing.T) {
	var d struct {
		Stages     described `json:"stages"`
		AntiCheat  described `json:"anti_cheat"`
		Extensions described `json:"extensions"`
	}
	if err := json.Unmarshal(capture(t, "describe"), &d); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, list := range []described{d.Stages, d.AntiCheat, d.Extensions} {
		for _, s := range list {
			got = append(got, s.ID)
			for _, r := range s.Requirements {
				got = append(got, r.ID)
			}
		}
	}
	want := []string{"S1", "S1.R1", "S1.R2", "S1.R3", "S1.R4", "S2", "S2.R1", "S2.R2", "S3", "S3.R1", "S3.R2", "AC1", "AC1", "X1", "X1.R1"}
	if !slices.Equal(got, want) {
		t.Errorf("describe: %v", got)
	}
}
