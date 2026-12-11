package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/RubensCordeiro/rq/internal/practice"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

var msgOutboxFull = fmt.Sprintf("The outbox is full (%d files). Run rq submit.", practice.OutboxLimit)

const (
	msgNotLoggedIn = "Not logged in. Run rq login, then rq submit."
	msgOffline     = "Saved in the outbox. Run rq submit when the site is back."
	msgRevoked     = "Not logged in or the token was revoked. Run rq login."
)

var (
	nonceArg     = regexp.MustCompile(`^[0-9a-f]{8,64}$`)
	debriefStage = regexp.MustCompile(`^S[0-9]+$`)
)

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

func enqueue(repo practice.Repo, runPath, nonce string) (string, error) {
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
	if filepath.Clean(runPath) == repo.OutboxFile(nonce) {
		return runPath, nil
	}
	return repo.Enqueue(nonce, rf.bytes)
}

type flushResult struct {
	lines    []string
	debriefs []string
	exit     int
	sent     int
	kept     int
}

func (r flushResult) text() string { return strings.Join(r.lines, "\n") }

func (r flushResult) fields() map[string]any {
	return map[string]any{"sent": r.sent, "kept": r.kept}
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
		if rf.file.Integrity == results.IntegrityModified {
			if err := env.Repo.Reject(strings.TrimSuffix(name, ".json"), msgNotSentModified); err != nil {
				return out, fault(err)
			}
			out = out.reject(exitPlayer, msgNotSentModified)
			continue
		}
		cat, err := env.Repo.QuestFolder(rf.file.Challenge).Messages()
		if err != nil {
			return out, err
		}
		if errs := results.Validate(rf.file, cat); len(errs) > 0 {
			out = out.reject(exitFault, fmt.Sprintf("Not sent: %s fails its own check: %v", name, errors.Join(errs...)))
			continue
		}
		reply, err := send(ctx, env, api, token, rf.bytes)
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
			if err := env.Repo.DropRejected(strings.TrimSuffix(name, ".json")); err != nil {
				return out, fault(err)
			}
			out.sent++
			out.lines = append(out.lines, sentLine(reply.Answer))
			for _, d := range reply.Answer.Debriefs {
				if !d.New || !debriefStage.MatchString(d.Stage) || !isSitePath(d.URL) {
					continue
				}
				link := displayServer(env.Server) + d.URL
				out.debriefs = append(out.debriefs, link)
				out.lines = append(out.lines, fmt.Sprintf("Debrief for %s: %s", d.Stage, link))
			}
		case reply.Code == http.StatusUnauthorized:
			return stop(out, len(files)-i, exitPlayer, msgRevoked), nil
		case reply.Code == http.StatusTooManyRequests || reply.Code >= 500:
			return stop(out, len(files)-i, exitOffline, msgOffline), nil
		case reply.Code >= 400 && reply.Code < 500:
			reason := truncate(reply.Reason, maxReasonBytes)
			if err := env.Repo.Reject(strings.TrimSuffix(name, ".json"), reason); err != nil {
				return out, fault(err)
			}
			out = out.reject(exitFault, fmt.Sprintf("The site did not accept %s: %s", name, shownReason(reason)))
		default:
			out = out.reject(exitFault, fmt.Sprintf("The site did not accept %s: %s", name, reply.Reason))
		}
	}
	return out, nil
}

const (
	maxRetryAfter  = 30 * time.Second
	maxReasonBytes = 2048
)

var retryWaits = []time.Duration{time.Second, 3 * time.Second}

func send(ctx context.Context, env Env, api Server, token string, body []byte) (submitReply, error) {
	for attempt := 0; ; attempt++ {
		reply, err := api.SubmitResult(ctx, token, body)
		if attempt == len(retryWaits) || !worthRetrying(reply, err) {
			return reply, err
		}
		wait := env.jittered(retryWaits[attempt])
		if reply.RetryAfter > 0 && (reply.Code == http.StatusTooManyRequests || reply.Code == http.StatusInternalServerError) {
			wait = min(reply.RetryAfter, maxRetryAfter)
		}
		if err := env.sleep(ctx, wait); err != nil {
			return submitReply{}, err
		}
	}
}

func worthRetrying(reply submitReply, err error) bool {
	if err != nil {
		return errors.Is(err, errSiteUnreachable)
	}
	switch reply.Code {
	case http.StatusTooManyRequests, http.StatusInternalServerError,
		http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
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

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

func shownReason(reason string) string {
	if strings.Contains(reason, "update rq and your Quest kit") {
		return "Update rq and your Quest kit."
	}
	return reason
}

// The link is the server address plus this text, so anything but a path could change the host.
func isSitePath(s string) bool {
	return strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "//") && !strings.ContainsFunc(s, unicode.IsControl)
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
	paths := env.Repo.Outbox()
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
		if rf.file.Integrity == results.IntegrityModified {
			return Report{}, playerError("%s", msgNotSentModified)
		}
		dest, err := enqueue(env.Repo, src, "")
		if errors.Is(err, practice.ErrOutboxFull) {
			return Report{}, playerError("%s", msgOutboxFull)
		}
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
			env.Repo.OutboxFile(arg),
			env.Repo.RejectedFile(arg),
			env.Repo.RunResults(arg),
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

const (
	errPending  = "authorization_pending"
	errSlowDown = "slow_down"
	errExpired  = "expired_token"
	errDenied   = "access_denied"
)

const (
	slowDownStep        = 5 * time.Second
	defaultPollInterval = 5 * time.Second
)

func deviceLogin(ctx context.Context, env Env, api Server) (string, error) {
	label, err := os.Hostname()
	if err != nil || label == "" {
		label = "rq"
	}
	code, err := api.StartDevice(ctx, label)
	if err != nil {
		return "", err
	}
	_, _ = fmt.Fprintf(env.Progress(), "Open %s?code=%s and approve.\n", code.VerificationURI, code.UserCode)
	wait := time.Duration(code.Interval) * time.Second
	if wait <= 0 {
		wait = defaultPollInterval
	}
	for {
		if err := env.sleep(ctx, wait); err != nil {
			return "", err
		}
		answer, err := api.PollDevice(ctx, code.DeviceCode)
		if err != nil {
			return "", err
		}
		switch answer.Error {
		case "":
			return answer.Token, nil
		case errPending:
		case errSlowDown:
			wait += slowDownStep
		case errExpired:
			return "", playerError("The code expired. Run rq login again.")
		case errDenied:
			return "", playerError("The login was denied.")
		default:
			return "", playerError("%s", answer.Error)
		}
	}
}
