package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/labtest"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

type box struct {
	t    *testing.T
	repo string
	exec string
}

func newBox(t *testing.T, bug string) box {
	t.Helper()
	repo := t.TempDir()
	work := filepath.Join(repo, "challenge", "starter")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile("testdata/logsum")
	if err != nil {
		t.Fatal(err)
	}
	script = bytes.Replace(script, []byte(`BUG = ""`), []byte(`BUG = "`+bug+`"`), 1)
	if err := os.WriteFile(filepath.Join(work, "logsum"), script, 0o755); err != nil {
		t.Fatal(err)
	}
	// The stand-in cannot reach datasrv from here, so it reads the peer's file from its own folder.
	peer, err := os.ReadFile("../../sandbox/seed/app.log")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "peer.log"), peer, 0o644); err != nil {
		t.Fatal(err)
	}
	exec, stop, err := labtest.Start(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	oldWork, oldTmp := workDir, tmpDir
	workDir, tmpDir = work, t.TempDir()
	t.Cleanup(func() { workDir, tmpDir = oldWork, oldTmp })
	return box{t: t, repo: repo, exec: exec}
}

func (b box) run(stage string) map[string]results.PartRequirement {
	b.t.Helper()
	out := b.t.TempDir()
	rqkit.Run(tester, map[string]string{
		"RQ_STAGES": stage, "RQ_SEED": "seed-1", "RQ_NONCE": "n", "RQ_OUT": out,
		"RQ_EXEC": b.exec, "RQ_REPO": b.repo,
	}, nil)
	part, err := results.ReadPart(out)
	if err != nil {
		b.t.Fatal(err)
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

func TestAStandInLogsumThatIsNotExecutableFailsS1R1WithNotExecutable(t *testing.T) {
	b := newBox(t, "")
	if err := os.Chmod(filepath.Join(workDir, "logsum"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := fails(t, b.run("S1"), "S1.R1", "not_executable")
	if r.Message != "/work/logsum is not executable" {
		t.Errorf("message %q", r.Message)
	}
}

func TestAGoodStandInPassesS1AndS2(t *testing.T) {
	b := newBox(t, "")

	passes(t, b.run("S1"), "S1.R1", "S1.R2")
	passes(t, b.run("S2"), "S2.R1", "S2.R2", "S2.R3", "S2.R4")
}

func TestAStandInThatDropsTheLastLineFailsS2R1WithWrongCountAndTheLevel(t *testing.T) {
	r := fails(t, newBox(t, "drops_last_line").run("S2"), "S2.R1", "wrong_count")

	level, _ := r.Params["level"].(string)
	got, _ := r.Params["got"].(float64)
	want, _ := r.Params["want"].(float64)
	if !slices.Contains([]string{"ERROR", "INFO", "WARN"}, level) || got != want-1 {
		t.Errorf("params %v", r.Params)
	}
}

func TestAStandInThatCountsTheWordErrorAnywhereFailsS2R1(t *testing.T) {
	r := fails(t, newBox(t, "error_anywhere").run("S2"), "S2.R1", "wrong_count")

	if r.Params["level"] != "ERROR" {
		t.Errorf("params %v", r.Params)
	}
}

func TestAStandInThatLoopsOnEmptyInputEndsS2R2WithRqTimeout(t *testing.T) {
	got := newBox(t, "loops_on_empty").run("S2")

	passes(t, got, "S2.R1")
	fails(t, got, "S2.R2", "rq.timeout")
}

func TestAMissingFileWithExit1FailsS4R1WithBadExit(t *testing.T) {
	r := fails(t, newBox(t, "missing_file_exits_1").run("S4"), "S4.R1", "bad_exit")

	if r.Message != "exit code was 1, expected 2" {
		t.Errorf("message %q", r.Message)
	}
}

func TestAGoodStandInPassesS4(t *testing.T) {
	passes(t, newBox(t, "").run("S4"), "S4.R1", "S4.R2", "S4.R3")
}

func TestATracebackInsteadOfOneLineFailsS4R2WithMessageLines(t *testing.T) {
	fails(t, newBox(t, "two_line_message").run("S4"), "S4.R2", "message_lines")
}

func TestAMessageWithoutThePathFailsS4R2WithMessageMissing(t *testing.T) {
	fails(t, newBox(t, "message_without_name").run("S4"), "S4.R2", "message_missing")
}

func TestAMessageOnStandardOutputFailsS4R3WithStdoutNotEmpty(t *testing.T) {
	fails(t, newBox(t, "message_on_stdout").run("S4"), "S4.R3", "stdout_not_empty")
}

func TestAGoodStandInPassesS3(t *testing.T) {
	passes(t, newBox(t, "").run("S3"), "S3.R1", "S3.R2", "S3.R3")
}

func TestTheTestersCopyOfThePeersLogEqualsTheSeedFile(t *testing.T) {
	sameFile(t, "app.log", "../../sandbox/seed/app.log")
}

func sameFile(t *testing.T, copied, source string) {
	t.Helper()
	a, err := os.ReadFile(copied)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Errorf("%s differs from %s", copied, source)
	}
}

func TestWrongCountsForThePeersFileFailS3R1(t *testing.T) {
	fails(t, newBox(t, "error_anywhere").run("S3"), "S3.R1", "wrong_count")
}

func TestAnUnreachableAddressWithExit1FailsS3R2WithBadExit(t *testing.T) {
	fails(t, newBox(t, "unreachable_exits_1").run("S3"), "S3.R2", "bad_exit")
}

func TestWaitingTooLongForAnUnreachableAddressEndsS3R2WithRqTimeoutAfter5Seconds(t *testing.T) {
	r := fails(t, newBox(t, "waits_for_the_address").run("S3"), "S3.R2", "rq.timeout")

	if r.Params["limit"] != 5000.0 {
		t.Errorf("params %v", r.Params)
	}
}

func TestAnUnreachableMessageWithoutTheAddressFailsS3R3WithMessageMissing(t *testing.T) {
	fails(t, newBox(t, "message_without_name").run("S3"), "S3.R3", "message_missing")
}

func TestAGoodStandInPassesS5(t *testing.T) {
	passes(t, newBox(t, "").run("S5"), "S5.R1", "S5.R2", "S5.R3", "S5.R4")
}

func TestAStandInThatWritesNoReportFailsS5R1(t *testing.T) {
	fails(t, newBox(t, "no_report").run("S5"), "S5.R1", "rq.files.missing")
}

func TestAReportWithWrongCountsFailsS5R2WithReportCountsWrong(t *testing.T) {
	fails(t, newBox(t, "error_anywhere").run("S5"), "S5.R2", "report_counts_wrong")
}

func TestAReportWithoutNotesFailsS5R3(t *testing.T) {
	got := newBox(t, "no_notes").run("S5")

	passes(t, got, "S5.R1", "S5.R2", "S5.R4")
	fails(t, got, "S5.R3", "rq.files.section_missing")
}

func TestAReportThatIsAppendedToFailsS5R4WithReportNotReplaced(t *testing.T) {
	fails(t, newBox(t, "appends_report").run("S5"), "S5.R4", "report_not_replaced")
}

func TestAStandInThatCachesByFileNameFailsAC1WithAnswersFixedData(t *testing.T) {
	fails(t, newBox(t, "caches_by_file_name").run("AC1"), "AC1", "answers_fixed_data")
}

func TestAGoodStandInPassesAC1AndX1(t *testing.T) {
	b := newBox(t, "")

	passes(t, b.run("AC1"), "AC1")
	passes(t, b.run("X1"), "X1.R1")
}

func TestPrintingEveryLevelWithLevelWarnFailsX1R1(t *testing.T) {
	r := fails(t, newBox(t, "ignores_level").run("X1"), "X1.R1", "wrong_line")

	if r.Params["line"] != 1.0 || r.Params["level"] != "WARN" {
		t.Errorf("params %v", r.Params)
	}
}

func TestHelpWithoutAUsageLineFailsS1R2WithUsageMissing(t *testing.T) {
	fails(t, newBox(t, "no_usage").run("S1"), "S1.R2", "usage_missing")
}

func TestWrongCountsForAFileArgumentFailS2R3(t *testing.T) {
	got := newBox(t, "wrong_for_files").run("S2")

	passes(t, got, "S2.R1")
	fails(t, got, "S2.R3", "wrong_count")
}

func TestNonZeroCountsForEmptyInputFailS2R2WithEmptyNotZero(t *testing.T) {
	fails(t, newBox(t, "silent_on_empty").run("S2"), "S2.R2", "empty_not_zero")
}

func TestCountingSlowerThan3SecondsFailsS2R4WithSlowCount(t *testing.T) {
	r := fails(t, newBox(t, "slow_on_big_input").run("S2"), "S2.R4", "slow_count")

	if r.Params["limit"] != 3000.0 {
		t.Errorf("params %v", r.Params)
	}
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
		t.Error("messages.en.json is stale: run make fixture-lab-catalog")
	}
}

func TestTheEmbeddedManifestEqualsTheChallengesManifest(t *testing.T) {
	sameFile(t, "challenge.yml", "../challenge.yml")
}

func TestAReportWithoutTheTitleFailsS5R1(t *testing.T) {
	r := fails(t, newBox(t, "no_title").run("S5"), "S5.R1", "rq.files.section_missing")

	if r.Message != `REPORT.md has no section "# logsum report"` {
		t.Errorf("message %q", r.Message)
	}
}

func TestACountsHeadingOfTheWrongLevelFailsS5R1(t *testing.T) {
	r := fails(t, newBox(t, "counts_as_h3").run("S5"), "S5.R1", "rq.files.section_missing")

	if r.Message != `REPORT.md has no section "## Counts"` {
		t.Errorf("message %q", r.Message)
	}
}

func TestAStandInThatDoesNothingFailsS4R3WithBadExit(t *testing.T) {
	fails(t, newBox(t, "does_nothing").run("S4"), "S4.R3", "bad_exit")
}

func TestNoLogsumAtAllFailsS4R3WithBadExit(t *testing.T) {
	b := newBox(t, "")
	if err := os.Remove(filepath.Join(workDir, "logsum")); err != nil {
		t.Fatal(err)
	}

	fails(t, b.run("S4"), "S4.R3", "bad_exit")
}

func TestRightNumbersInTheWrongOrderFailS2R1NamingTheFirstWrongLine(t *testing.T) {
	r := fails(t, newBox(t, "reversed_order").run("S2"), "S2.R1", "wrong_line")

	if r.Params["line"] != 1.0 || r.Params["level"] != "ERROR" || !strings.HasPrefix(r.Message, "output line 1 should be ERROR ") {
		t.Errorf("params %v, message %q", r.Params, r.Message)
	}
}

func TestAFourthLineFailsS2R1NamingTheExtraLine(t *testing.T) {
	r := fails(t, newBox(t, "prints_a_total").run("S2"), "S2.R1", "extra_lines")

	if r.Message != "output line 4 is extra, lines expected: 3" {
		t.Errorf("message %q", r.Message)
	}
}

func TestAReportWithFixedCountsFailsS5R1AndS5R3(t *testing.T) {
	got := newBox(t, "fixed_report").run("S5")

	fails(t, got, "S5.R1", "report_counts_wrong")
	fails(t, got, "S5.R3", "report_counts_wrong")
}

func TestAReportWithASecondCountsSectionFailsS5R4WithReportNotReplaced(t *testing.T) {
	fails(t, newBox(t, "prepends_report").run("S5"), "S5.R4", "report_not_replaced")
}

func TestAStandInThatCountsAnUpperCaseERRORInTheTextFailsS2R1(t *testing.T) {
	r := fails(t, newBox(t, "upper_error_anywhere").run("S2"), "S2.R1", "wrong_count")

	if r.Params["level"] != "ERROR" {
		t.Errorf("params %v", r.Params)
	}
}
