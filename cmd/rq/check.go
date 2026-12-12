package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/RubensCordeiro/rq/internal/fsx"
	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/rqkit/quality"
)

const qualityNote = "This never changes whether a Challenge passes."

const statusNotRun quality.Status = "not_run"

var qualityCommand = command{
	name:      "check",
	summary:   "run the Quality checks in your app's container (rq check)",
	needsRepo: true,
	needsLock: true,
	run:       runQualityCheck,
}

type checkOutcome struct {
	check    quality.Check
	status   quality.Status
	findings []quality.Finding
}

func runQualityCheck(ctx context.Context, env Env, args Args) (Report, error) {
	if len(args.Pos) > 0 {
		return Report{}, playerError("usage: rq check")
	}
	q, err := loadQuestStack(env, args)
	if err != nil {
		return Report{}, err
	}
	if !q.hasApp {
		return Report{}, playerError("quests/%s has no challenge folder, so there is nothing to check", q.quest.Folder)
	}
	hashes, err := q.quest.Hashes()
	if err != nil {
		return Report{}, err
	}
	started := env.Now().UTC().Format(time.RFC3339)
	runs := filepath.Join(env.Repo.Dir, ".rq", "run")
	reportPath := filepath.Join(runs, "quality.json")
	if err := os.Remove(reportPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Report{}, fault(fmt.Errorf("cannot remove the old %s: %w", reportPath, err))
	}

	outcomes, reason, err := runQualityChecks(ctx, env, q)
	if err != nil {
		return Report{}, err
	}

	if reason == "" {
		rep := qualityFileReport(outcomes, hashes.Tree, started)
		data, err := rep.Marshal()
		if err == nil {
			if err = os.MkdirAll(runs, 0o755); err == nil {
				err = fsx.WriteAtomic(reportPath, data, 0o644)
			}
		}
		if err != nil {
			return Report{}, fault(fmt.Errorf("cannot write %s: %w", reportPath, err))
		}
	}
	return qualityReport(env, outcomes, reason), nil
}

func runQualityChecks(ctx context.Context, env Env, q questStack) ([]checkOutcome, string, error) {
	file, err := readQualityFile(filepath.Join(q.quest.Dir, "challenge", "starter", "quality.yml"))
	if err != nil {
		return nil, "", err
	}
	outcomes := make([]checkOutcome, len(file.Checks))
	for i, c := range file.Checks {
		outcomes[i] = checkOutcome{check: c, status: statusNotRun, findings: []quality.Finding{}}
	}
	reason := runChecksUntilStop(ctx, env, q, outcomes)
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	return outcomes, reason, nil
}

func qualityFileReport(outcomes []checkOutcome, tree, started string) quality.Report {
	rep := quality.Report{Schema: quality.SchemaVersion, RepoTreeHash: tree, StartedAt: started}
	for _, o := range outcomes {
		rep.Checks = append(rep.Checks, quality.Result{
			ID: o.check.ID, Category: o.check.Category, Title: o.check.Title,
			Status: o.status, Findings: o.findings,
		})
	}
	return rep
}

func readQualityFile(path string) (quality.File, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return quality.File{}, fault(errors.New("challenge/starter/quality.yml is missing, so there is nothing to run"))
	}
	if err != nil {
		return quality.File{}, fault(fmt.Errorf("cannot read quality.yml: %w", err))
	}
	file, err := quality.Decode(data)
	if err != nil {
		return quality.File{}, fault(fmt.Errorf("challenge/starter/quality.yml is not valid: %w", err))
	}
	if errs := quality.Validate(file); len(errs) > 0 {
		msgs := make([]string, len(errs))
		for i, e := range errs {
			msgs[i] = "  " + e.Error()
		}
		return quality.File{}, fault(fmt.Errorf("challenge/starter/quality.yml is not valid:\n%s", strings.Join(msgs, "\n")))
	}
	slices.SortFunc(file.Checks, func(a, b quality.Check) int { return strings.Compare(a.ID, b.ID) })
	return file, nil
}

func runChecksUntilStop(ctx context.Context, env Env, q questStack, outcomes []checkOutcome) string {
	eng := env.engine()
	if _, err := eng.Version(ctx); err != nil {
		return err.Error()
	}
	nonce, err := randomHex(16)
	if err != nil {
		return err.Error()
	}
	codeDir := filepath.Join("challenge", "starter")
	for i := range outcomes {
		c := outcomes[i].check
		var out bytes.Buffer
		limit := time.Duration(c.TimeoutS) * time.Second
		exit, overTime, err := runTester(ctx, env, eng, q.profiles("app"), stack.RunOpts{
			Service: "app",
			Args:    []string{"sh", "-c", c.Run},
			Name:    testerPrefix + nonce,
			Stdout:  &out,
			Stderr:  &out,
		}, limit)
		who := c.ID + " " + c.Category
		switch {
		case ctx.Err() != nil:
			return ""
		case overTime:
			return fmt.Sprintf("%s: the check ran longer than its timeout_s of %d seconds and was stopped", who, c.TimeoutS)
		case err != nil:
			return fmt.Sprintf("%s: docker could not run the check: %v", who, err)
		case exit == 125 || (exit != 0 && missingImage(out.String())):
			return fmt.Sprintf("%s: the app image is missing or cannot start (exit %d). Run rq start to build it.%s", who, exit, logTail(out.String()))
		case exit == 126 || exit == 127:
			return fmt.Sprintf("%s: the tool was not found or cannot run (exit %d).%s", who, exit, logTail(out.String()))
		}
		status, findings := c.Judge(exit, out.String(), codeDir)
		outcomes[i].status, outcomes[i].findings = status, findings
	}
	return ""
}

func qualityLines(outcomes []checkOutcome) (string, map[quality.Status]int) {
	var text strings.Builder
	counts := map[quality.Status]int{}
	for _, o := range outcomes {
		counts[o.status]++
		label := strings.ReplaceAll(string(o.status), "_", " ")
		fmt.Fprintf(&text, "%s %s: %s\n", o.check.ID, o.check.Category, label)
		if o.status == quality.Warn || o.status == quality.Fail {
			for _, f := range o.findings {
				fmt.Fprintf(&text, "  %s:%d: %s\n", f.Path, f.Line, f.Text)
			}
		}
	}
	fmt.Fprintf(&text, "Quality: %d pass, %d warn, %d fail", counts[quality.Pass], counts[quality.Warn], counts[quality.Fail])
	if n := counts[statusNotRun]; n > 0 {
		fmt.Fprintf(&text, ", %d not run", n)
	}
	fmt.Fprintf(&text, ". %s", qualityNote)
	return text.String(), counts
}

func qualityReport(env Env, outcomes []checkOutcome, reason string) Report {
	text, counts := qualityLines(outcomes)
	checks := make([]map[string]any, len(outcomes))
	for i, o := range outcomes {
		checks[i] = map[string]any{"id": o.check.ID, "category": o.check.Category, "status": o.status, "findings": o.findings}
	}
	fields := map[string]any{
		"checks":  checks,
		"summary": map[quality.Status]int{quality.Pass: counts[quality.Pass], quality.Warn: counts[quality.Warn], quality.Fail: counts[quality.Fail]},
	}
	rep := Report{Text: text, Fields: fields}
	if reason != "" {
		rep.Exit = exitFault
		fields["error"] = reason
		if !env.JSON {
			fmt.Fprintf(env.Stderr, "rq: %s\n", reason)
		}
	}
	return rep
}
