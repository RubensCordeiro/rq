package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/rqexec"
	"github.com/RubensCordeiro/rq/rqkit/rqfiles"
	"github.com/RubensCordeiro/rq/rqkit/rqseed"
)

func quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func onBox(t *rqkit.T, script string, stdin string) rqexec.Result {
	// The longest allowed timeout, so that the Requirement's own deadline is the one that ends a hung command.
	return rqexec.On(t, "box").Run(rqexec.Cmd{Script: script, Stdin: []byte(stdin), Timeout: 30 * time.Second})
}

func logsum(t *rqkit.T, stdin string, args ...string) rqexec.Result {
	script := "cd " + quote(workDir) + " && " + quote(workDir+"/logsum")
	for _, a := range args {
		script += " " + quote(a)
	}
	return onBox(t, script, stdin)
}

func writeFile(t *rqkit.T, path, text string) {
	exited(t, onBox(t, "cat > "+quote(path), text), 0)
}

func exited(t *rqkit.T, r rqexec.Result, want int) {
	if r.ExitCode != want {
		t.Detail("stderr: %s", r.Stderr)
		t.Fail(msgBadExit, rqkit.P{"got": r.ExitCode, "want": want})
	}
}

func counted(t *rqkit.T, r rqexec.Result, want counts) {
	exited(t, r, 0)
	printed(t, r.Stdout, want.lines()...)
}

// printed fails on the first line of standard output that differs from want, or is one too many.
func printed(t *rqkit.T, stdout []byte, want ...countLine) {
	var lines []string
	if text := strings.TrimSuffix(string(stdout), "\n"); text != "" {
		lines = strings.Split(text, "\n")
	}
	for i, w := range want {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		if line == w.String() {
			continue
		}
		t.Detail("output line %d: %q", i+1, line)
		if rest, ok := strings.CutPrefix(line, w.level+" "); ok {
			if n, err := strconv.Atoi(rest); err == nil && n != w.n {
				t.Fail(msgWrongCount, rqkit.P{"level": w.level, "got": n, "want": w.n})
			}
		}
		t.Fail(msgWrongLine, rqkit.P{"line": i + 1, "level": w.level, "want": w.n})
	}
	if len(lines) > len(want) {
		t.Detail("output line %d: %q", len(want)+1, lines[len(want)])
		t.Fail(msgExtraLines, rqkit.P{"line": len(want) + 1, "want": len(want)})
	}
}

func executable(t *rqkit.T) {
	file := quote(workDir + "/logsum")
	r := onBox(t, "test -f "+file+" && test -x "+file, "")
	t.Check(r.ExitCode == 0, msgNotExecutable, rqkit.P{"path": "/work/logsum"})
}

func help(t *rqkit.T) {
	r := logsum(t, "", "--help")
	exited(t, r, 0)
	t.Check(strings.HasPrefix(string(r.Stdout), "usage:"), msgUsageMissing, nil)
}

func countsStdin(t *rqkit.T) {
	log, want := seededLog(t, 40)
	counted(t, logsum(t, log), want)
}

func countsEmpty(t *rqkit.T) {
	r := logsum(t, "")
	exited(t, r, 0)
	t.Check(strings.TrimSuffix(string(r.Stdout), "\n") == counts{}.String(), msgEmptyNotZero, nil)
}

func countsFile(t *rqkit.T) {
	log, want := seededLog(t, 40)
	path := fmt.Sprintf("%s/rq-%s.log", tmpDir, rqseed.Token(t, 8))
	writeFile(t, path, log)
	counted(t, logsum(t, "", path), want)
}

func countsFast(lines int, within time.Duration) func(*rqkit.T) {
	return func(t *rqkit.T) {
		log, want := seededLog(t, lines)
		r := logsum(t, log)
		counted(t, r, want)
		limit := t.Limit(within)
		t.Check(r.Duration <= limit, msgSlowCount, rqkit.P{"got": r.Duration.Milliseconds(), "limit": limit.Milliseconds()})
	}
}

func missingFile(t *rqkit.T) (path string, r rqexec.Result) {
	path = "no-such-" + rqseed.Token(t, 8) + ".log"
	return path, logsum(t, "", path)
}

func missingFileExit(t *rqkit.T) {
	_, r := missingFile(t)
	exited(t, r, 2)
}

func oneLineNaming(t *rqkit.T, r rqexec.Result, want string) {
	text := strings.TrimSuffix(string(r.Stderr), "\n")
	lines := 0
	if text != "" {
		lines = strings.Count(text, "\n") + 1
	}
	if lines != 1 {
		t.Detail("standard error: %q", text)
		t.Fail(msgMessageLines, rqkit.P{"got": lines})
	}
	if !strings.Contains(text, want) {
		t.Detail("standard error: %q", text)
		t.Fail(msgMessageMissing, rqkit.P{"want": want})
	}
}

func missingFileMessage(t *rqkit.T) {
	path, r := missingFile(t)
	oneLineNaming(t, r, path)
}

func missingFileQuiet(t *rqkit.T) {
	_, r := missingFile(t)
	exited(t, r, 2)
	t.Check(len(r.Stdout) == 0, msgStdoutNotEmpty, rqkit.P{"bytes": len(r.Stdout)})
}

const (
	peerURL = "http://datasrv:8080/app.log"
	// Nothing listens on port 9.
	deadURL = "http://datasrv:9/app.log"
)

func countsURL(t *rqkit.T) {
	counted(t, logsum(t, "", "--url", peerURL), countLevels(peerLog))
}

func unreachableExit(t *rqkit.T) {
	exited(t, logsum(t, "", "--url", deadURL), 3)
}

func unreachableMessage(t *rqkit.T) {
	oneLineNaming(t, logsum(t, "", "--url", deadURL), deadURL)
}

// The box sees this folder as /work.
const reportFile = "challenge/starter/REPORT.md"

func writeReport(t *rqkit.T, lines int) counts {
	log, want := seededLog(t, lines)
	exited(t, logsum(t, log, "--report"), 0)
	return want
}

func report(t *rqkit.T) *rqfiles.Doc {
	return rqfiles.Markdown(t, reportFile)
}

func holds(s rqfiles.Section, want counts) bool {
	return slices.ContainsFunc(s.CodeBlocks, func(block string) bool { return strings.TrimSpace(block) == want.String() })
}

// rqfiles finds a heading by its text at any level and returns only the first, so headings are counted here.
func headings(t *rqkit.T, heading string) int {
	n, fenced := 0, false
	for _, line := range strings.Split(string(rqfiles.Read(t, reportFile)), "\n") {
		if strings.HasPrefix(line, "```") {
			fenced = !fenced
		}
		if !fenced && strings.TrimRight(line, " \r") == heading {
			n++
		}
	}
	return n
}

func requireHeading(t *rqkit.T, heading string) {
	if headings(t, heading) == 0 {
		t.Fail(rqkit.MsgFilesSectionMissing, rqkit.P{"file": "REPORT.md", "section": heading})
	}
}

// A second Counts section means an older report was kept.
func countsSection(t *rqkit.T) rqfiles.Section {
	requireHeading(t, "## Counts")
	t.Check(headings(t, "## Counts") == 1, msgReportNotReplaced, nil)
	return report(t).Section("Counts")
}

func freshReport(t *rqkit.T) {
	want := writeReport(t, 30)
	t.Check(holds(countsSection(t), want), msgReportCountsWrong, nil)
}

func reportHasCounts(t *rqkit.T) {
	freshReport(t)
	requireHeading(t, "# logsum report")
}

func reportCounts(t *rqkit.T) {
	freshReport(t)
}

func reportHasNotes(t *rqkit.T) {
	freshReport(t)
	report(t).Section("Notes")
}

func reportReplaced(t *rqkit.T) {
	writeReport(t, 30)
	// More lines, so the counts of the two runs cannot be equal.
	want := writeReport(t, 50)
	t.Check(holds(countsSection(t), want), msgReportNotReplaced, nil)
}

func freshData(t *rqkit.T) {
	path := fmt.Sprintf("%s/rq-%s.log", tmpDir, rqseed.Token(t, 8))
	answer := func(lines int) string {
		log, _ := seededLog(t, lines)
		writeFile(t, path, log)
		return string(logsum(t, "", path).Stdout)
	}
	// Different sizes, so honest answers cannot be equal.
	first, second := answer(30), answer(50)
	t.Check(first != second, msgAnswersFixedData, nil)
}

func onlyWarn(t *rqkit.T) {
	log, want := seededLog(t, 40)
	r := logsum(t, log, "--level", "WARN")
	exited(t, r, 0)
	printed(t, r.Stdout, want.lines()[slices.Index(levels, "WARN")])
}
