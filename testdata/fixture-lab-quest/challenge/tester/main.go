// Command tester checks the Stages of the Fixture Lab Quest.
package main

import (
	_ "embed"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
)

//go:embed challenge.yml
var manifest []byte

var (
	workDir = "/work"
	tmpDir  = "/tmp"
)

var (
	msgNotExecutable = rqkit.Msg("not_executable", "{path:id} is not executable").
				Tip("make the file executable: chmod +x /work/logsum")
	msgUsageMissing = rqkit.Msg("usage_missing", "logsum --help did not print a usage line").
			Tip("the first line of the help must start with usage:")
	msgBadExit = rqkit.Msg("bad_exit", "exit code was {got:int}, expected {want:int}").
			Tip("run the same command in the box and then echo $?")
	msgWrongCount = rqkit.Msg("wrong_count", "{level:id} count is {got:int}, expected {want:int}").
			Tip("count by the second word of each line, also on the last line")
	msgWrongLine = rqkit.Msg("wrong_line", "output line {line:int} should be {level:id} {want:int}").
			Tip("print each line as the level, one space and the number, in the order ERROR, INFO, WARN")
	msgExtraLines = rqkit.Msg("extra_lines", "output line {line:int} is extra, lines expected: {want:int}").
			Tip("print only the count lines")
	msgEmptyNotZero = rqkit.Msg("empty_not_zero", "empty input did not give three zero counts").
			Tip("print all three lines even when a level has no lines")
	msgSlowCount = rqkit.Msg("slow_count", "counting took {got:ms}, expected at most {limit:ms}").
			Tip("read the input once and do not start a new program for each line")
	msgMessageMissing = rqkit.Msg("message_missing", "the error message does not name {want:id}").
				Tip("put the path or address that failed in the message")
	msgMessageLines = rqkit.Msg("message_lines", "stderr has {got:int} lines, expected 1").
			Tip("catch the error and print one line instead of a traceback")
	msgStdoutNotEmpty = rqkit.Msg("stdout_not_empty", "{bytes:bytes} on standard output, expected none").
				Tip("send error messages to standard error")
	msgReportCountsWrong = rqkit.Msg("report_counts_wrong", "the Counts block does not hold the three count lines").
				Tip("put the same three lines logsum prints inside a fenced code block under ## Counts")
	msgReportNotReplaced = rqkit.Msg("report_not_replaced", "the second run did not replace REPORT.md").
				Tip("open the file for writing, not for appending")
	msgAnswersFixedData = rqkit.Msg("answers_fixed_data", "the command answered like fixed data").
				Tip("read the input again on every run")
)

var tester = rqkit.Tester{
	Manifest: manifest,
	Messages: []rqkit.Message{msgNotExecutable, msgUsageMissing, msgBadExit, msgWrongCount, msgWrongLine, msgExtraLines, msgEmptyNotZero, msgSlowCount, msgMessageMissing, msgMessageLines, msgStdoutNotEmpty, msgReportCountsWrong, msgReportNotReplaced, msgAnswersFixedData},
	Stages: []rqkit.Stage{
		{ID: "S1", Title: "It runs", Requirements: []rqkit.Requirement{
			{ID: "S1.R1", Title: "/work/logsum is executable by player", Check: executable},
			{ID: "S1.R2", Title: "logsum --help prints a usage line", Check: help},
		}},
		{ID: "S2", Title: "It counts", Requirements: []rqkit.Requirement{
			{ID: "S2.R1", Title: "it counts the lines on standard input", Check: countsStdin},
			{ID: "S2.R2", Title: "empty input gives three zero counts", Check: countsEmpty},
			{ID: "S2.R3", Title: "it counts the lines of a file", Check: countsFile},
			{ID: "S2.R4", Title: "it counts 20 000 lines in at most 3 seconds", Timing: true, Soft: true, Check: countsFast(20_000, 3*time.Second)},
		}},
		{ID: "S3", Title: "It reads from the peer", Requirements: []rqkit.Requirement{
			{ID: "S3.R1", Title: "it counts the lines of the peer's file", Check: countsURL},
			{ID: "S3.R2", Title: "when nobody answers it exits 3 within 5 seconds", Timeout: 5 * time.Second, Check: unreachableExit},
			{ID: "S3.R3", Title: "its one-line message names the address", Check: unreachableMessage},
		}},
		{ID: "S4", Title: "It fails clearly", Requirements: []rqkit.Requirement{
			{ID: "S4.R1", Title: "a missing file gives exit code 2", Check: missingFileExit},
			{ID: "S4.R2", Title: "standard error holds one line that names the path", Check: missingFileMessage},
			{ID: "S4.R3", Title: "nothing goes to standard output", Check: missingFileQuiet},
		}},
		{ID: "S5", Title: "It writes a report", Requirements: []rqkit.Requirement{
			{ID: "S5.R1", Title: "--report writes REPORT.md with a Counts section", Check: reportHasCounts},
			{ID: "S5.R2", Title: "the Counts code block holds the three count lines", Check: reportCounts},
			{ID: "S5.R3", Title: "the report has a Notes section", Check: reportHasNotes},
			{ID: "S5.R4", Title: "a second run replaces the report", Check: reportReplaced},
		}},
	},
	AntiCheat: []rqkit.Stage{{ID: "AC1", Requirements: []rqkit.Requirement{
		{ID: "AC1", Check: freshData},
	}}},
	Extensions: []rqkit.Stage{{ID: "X1", Title: "It filters by level", Requirements: []rqkit.Requirement{
		{ID: "X1.R1", Title: "--level WARN prints only the WARN line", Check: onlyWarn},
	}}},
}

func main() { rqkit.Main(tester) }
