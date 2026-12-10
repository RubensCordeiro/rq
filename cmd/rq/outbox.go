package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/RubensCordeiro/rq/internal/fsx"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/RubensCordeiro/rq/internal/kits"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

const (
	msgNotLoggedIn = "Not logged in. Run rq login, then rq submit."
	msgOffline     = "Saved in the outbox (site not reachable). Run rq submit when the site is back."
	msgRevoked     = "The token is missing or revoked. Run rq login, then rq submit."
)

var nonceArg = regexp.MustCompile(`^[0-9a-f]{8,64}$`)

type runFile struct {
	path  string
	bytes []byte
	file  results.File
}

func readRunFile(path string) (runFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return runFile{}, playerError("cannot read %s: %v", path, err)
	}
	rf := runFile{path: path, bytes: data}
	if err := json.Unmarshal(data, &rf.file); err != nil {
		return runFile{}, &ExitError{Code: exitFault, Msg: fmt.Sprintf("%s is not a results file: %v", path, err), Err: err}
	}
	return rf, nil
}

func (r runFile) startedAt() time.Time {
	t, _ := time.Parse(time.RFC3339, r.file.Meta.StartedAt)
	return t
}

func outboxDir(repo string) string {
	return filepath.Join(repo, ".rq", "outbox")
}

func listOutbox(repo string) []string {
	files, _ := filepath.Glob(filepath.Join(outboxDir(repo), "*.json"))
	return files
}

func enqueue(repo, runPath, nonce string) (string, error) {
	rf, err := readRunFile(runPath)
	if err != nil {
		return "", err
	}
	if nonce == "" {
		nonce = rf.file.Meta.Nonce
	}
	if nonce == "" || nonce != filepath.Base(nonce) {
		return "", &ExitError{Code: exitFault, Msg: fmt.Sprintf("%s has no usable nonce", runPath)}
	}
	dest := filepath.Join(outboxDir(repo), nonce+".json")
	if filepath.Clean(runPath) == dest {
		return dest, nil
	}
	if err := os.MkdirAll(outboxDir(repo), 0o755); err != nil {
		return "", &ExitError{Code: exitFault, Msg: fmt.Sprintf("cannot create the outbox: %v", err), Err: err}
	}
	if err := fsx.WriteAtomic(dest, rf.bytes, 0o644); err != nil {
		return "", &ExitError{Code: exitFault, Msg: fmt.Sprintf("cannot write the outbox: %v", err), Err: err}
	}
	return dest, nil
}

type flushResult struct {
	lines []string
	exit  int
	sent  int
	kept  int
}

func (r flushResult) text() string { return strings.Join(r.lines, "\n") }

func (r flushResult) fields() map[string]any {
	return map[string]any{"sent": r.sent, "kept": r.kept}
}

func messagesFor(repo, challenge string) (results.Catalog, error) {
	path := filepath.Join(repo, "quests", kits.FolderName(challenge), "challenge", "tester", "messages.en.json")
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return results.Catalog{}, nil
	}
	c, err := results.ReadCatalog(path)
	if err != nil {
		return results.Catalog{}, fault(fmt.Errorf("cannot read %s: %w", path, err))
	}
	return c, nil
}

func flush(ctx context.Context, env Env, paths []string) (flushResult, error) {
	var out flushResult
	if len(paths) == 0 {
		return out, nil
	}
	creds, err := readCredentials(env.ConfigDir)
	if err != nil {
		return out, err
	}
	token := creds[originOf(env.Server)].Token
	if token == "" {
		out.lines = []string{msgNotLoggedIn}
		out.exit = exitPlayer
		out.kept = len(paths)
		return out, nil
	}

	var files []runFile
	for _, p := range paths {
		rf, err := readRunFile(p)
		if err != nil {
			var ee *ExitError
			msg := err.Error()
			if errors.As(err, &ee) {
				msg = ee.Msg
			}
			out = out.reject(exitFault, "Not sent: "+msg)
			continue
		}
		files = append(files, rf)
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].startedAt().Before(files[j].startedAt()) })

	api := env.api()
	for i, rf := range files {
		name := filepath.Base(rf.path)
		if rf.file.Status == results.Error {
			out = out.reject(exitFault, fmt.Sprintf("Not sent: %s is an error run. Fix the cause and run rq test again.", name))
			continue
		}
		cat, err := messagesFor(env.RepoDir, rf.file.Challenge)
		if err != nil {
			return out, err
		}
		if errs := results.Validate(rf.file, cat); len(errs) > 0 {
			out = out.reject(exitFault, fmt.Sprintf("Not sent: %s fails its own check: %v", name, errors.Join(errs...)))
			continue
		}
		reply, err := api.SubmitResult(ctx, token, rf.bytes)
		switch {
		case errors.Is(err, errSiteUnreachable):
			return stop(out, len(files)-i, exitOffline, msgOffline), nil
		case err != nil:
			return out, err
		}
		switch {
		case reply.Code == http.StatusOK:
			if err := os.Remove(rf.path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return out, fault(err)
			}
			out.sent++
			out.lines = append(out.lines, sentLine(reply.Answer))
		case reply.Code == http.StatusUnauthorized:
			return stop(out, len(files)-i, exitPlayer, msgRevoked), nil
		case reply.Code == http.StatusTooManyRequests || reply.Code >= 500:
			return stop(out, len(files)-i, exitOffline, msgOffline), nil
		default:
			out = out.reject(exitFault, fmt.Sprintf("The site did not accept %s: %s", name, reply.Reason))
		}
	}
	return out, nil
}

func (r flushResult) reject(code int, line string) flushResult {
	r.lines = append(r.lines, line)
	r.exit = code
	r.kept++
	return r
}

func stop(out flushResult, left, code int, line string) flushResult {
	out.lines = append(out.lines, line)
	out.kept += left
	out.exit = code
	return out
}

func sentLine(a submitAnswer) string {
	if a.Quest.State == "cleared" {
		return fmt.Sprintf("Quest cleared. %d XP.", a.XP.Total)
	}
	return fmt.Sprintf("Result sent: %s. %d XP.", a.Status, a.XP.Total)
}

var submitCommand = command{
	name:      "submit",
	summary:   "send the outbox to the site (rq submit [nonce|file])",
	needsRepo: true,
	needsLock: true,
	run:       runSubmit,
}

func runSubmit(ctx context.Context, env Env, args Args) (Report, error) {
	if len(args.Pos) > 1 {
		return Report{}, playerError("usage: rq submit [nonce|file]")
	}
	paths := listOutbox(env.RepoDir)
	if len(args.Pos) == 1 {
		src, err := submitSource(env, args.Pos[0])
		if err != nil {
			return Report{}, err
		}
		rf, err := readRunFile(src)
		if err != nil {
			return Report{}, err
		}
		if rf.file.Status == results.Error {
			return Report{}, &ExitError{Code: exitFault, Msg: fmt.Sprintf("%s is an error run, so it is not sent", src)}
		}
		dest, err := enqueue(env.RepoDir, src, "")
		if err != nil {
			return Report{}, err
		}
		paths = []string{dest}
	}
	if len(paths) == 0 {
		return Report{Text: "Nothing to send.", Fields: map[string]any{"sent": 0, "kept": 0}}, nil
	}
	out, err := flush(ctx, env, paths)
	if err != nil {
		return Report{}, err
	}
	return Report{Text: out.text(), Exit: out.exit, Fields: out.fields()}, nil
}

func submitSource(env Env, arg string) (string, error) {
	if nonceArg.MatchString(arg) {
		for _, p := range []string{
			filepath.Join(outboxDir(env.RepoDir), arg+".json"),
			filepath.Join(env.RepoDir, ".rq", "run", arg, "results.json"),
		} {
			if _, err := os.Stat(p); err == nil {
				return p, nil
			}
		}
	}
	if !filepath.IsAbs(arg) {
		arg = filepath.Join(env.Cwd, arg)
	}
	if _, err := os.Stat(arg); err != nil {
		return "", playerError("no run or file called %q", filepath.Base(arg))
	}
	return filepath.Clean(arg), nil
}
