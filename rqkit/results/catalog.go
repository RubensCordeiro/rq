package results

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"
)

type Catalog struct {
	Challenge string                  `json:"challenge"`
	Messages  map[string]CatalogEntry `json:"messages"`
	Titles    map[string]string       `json:"titles"`
}

type CatalogEntry struct {
	EN     string            `json:"en"`
	Tip    string            `json:"tip,omitempty"`
	Params map[string]string `json:"params"`
}

type BuiltinMessage struct {
	Code     string
	Template string
}

var builtin = []BuiltinMessage{
	{"rq.timeout", "did not answer in {limit:ms}"},
	{"rq.http.refused", "connection to {service:id} refused"},
	{"rq.http.status", "{method:id} {path:id} returned {got:int}, expected {want:int}"},
	{"rq.http.bad_json", "{path:id} did not return valid JSON"},
	{"rq.files.missing", "{file:id} does not exist"},
	{"rq.files.section_missing", "{file:id} has no section \"{section:id}\""},
	{"rq.files.outside_repo", "{file:id} points outside the repo"},
	{"rq.files.not_a_file", "{file:id} is not a regular file"},
	{"rq.files.too_large", "{file:id} is larger than {limit:bytes}"},
	{"rq.not_run.earlier_stage", "not run: an earlier Stage failed"},
	{"rq.not_run.budget", "not run: the time budget of the run was used up"},
	{"rq.not_run.machine", "not run: this machine is too slow or busy for timing checks"},
	{"rq.not_run.integrity", "not run: an integrity check failed"},
	{"rq.integrity.image_modified", "{service:id} is running an image that is not the pinned one"},
	{"rq.start.not_healthy", "{service:id} did not become healthy"},
	{"rq.start.oom", "{service:id} was killed: it ran out of memory"},
	{"rq.error.machine_too_slow", "this machine is too slow or busy for timing check {req:id}"},
	{"rq.error.tester_timeout", "the Tester itself ran out of time in {req:id}"},
	{"rq.error.tester_panic", "the Tester crashed in {req:id}"},
	{"rq.error.stage_killed", "The Tester ran over its time and was stopped"},
	{"rq.error.channel_undeclared", "channel {channel:id} is not listed in the manifest"},
	{"rq.exec.unreachable", "could not reach {machine:id} over SSH on port 2222"},
	{"rq.exec.file_missing", "could not read the file {path:id}"},
	{"rq.error.exec_hostkey", "the host key of {machine:id} does not match known_hosts"},
	{"rq.error.exec_auth", "{machine:id} refused the Tester's SSH key"},
	{"rq.error.exec_as_refused", "the Tester may not run commands as {as:id} on {machine:id}"},
	{"rq.probe.player_failed", "{probe:id} failed: exit code {exit_code:int}"},
	{"rq.error.probe_failed", "rq could not collect {probe:id}"},
	{"rq.probe.skipped", "{probe:id} did not run because an earlier step failed"},
	{"rq.error.facts_changed", "facts.json changed after rq wrote it"},

	{"rq.net.refused", "connection to {addr:id} refused"},
	{"rq.net.reset", "{addr:id} reset the connection"},
	{"rq.net.short_read", "read {got:int} bytes, expected {want:int}"},
	{"rq.net.closed_early", "the connection closed after {got:int} bytes, expected {want:int}"},
	{"rq.net.no_delimiter", "read {got:int} bytes and did not find the end marker"},
	{"rq.net.tls_untrusted", "the server's certificate is not signed by an authority in the trust file"},
	{"rq.net.tls_name", "the server's certificate is not valid for {want:id}"},
	{"rq.net.tls_expired", "the server's certificate has expired or is not valid yet"},
	{"rq.net.tls_version", "the server's TLS version is {got:id}, expected {want:id}"},

	{"rq.exec.start_failed", "the program on {machine:id} stopped with exit code {exit_code:int} before its port opened"},
	{"rq.exec.not_listening", "nothing listened on port {port:id} within {limit:ms}"},

	{"rq.error.fake_unreachable", "the Fake {fake:id} did not answer on its admin side"},
	{"rq.error.fake_too_old", "the Fake {fake:id} is version {version:id}, this Challenge needs {min_version:id} or newer"},
	{"rq.error.fake_script_invalid", "the Fake {fake:id} did not accept the script"},
	{"rq.error.fake_log_dropped", "the Fake {fake:id} lost {dropped:int} log entries"},
}

func Builtin() []BuiltinMessage {
	return append([]BuiltinMessage(nil), builtin...)
}

func BuiltinEntry(code string) (CatalogEntry, bool) {
	e, ok := builtinEntries[code]
	if !ok {
		return CatalogEntry{}, false
	}
	return copyEntry(e), true
}

func copyEntry(e CatalogEntry) CatalogEntry {
	p := make(map[string]string, len(e.Params))
	for k, v := range e.Params {
		p[k] = v
	}
	e.Params = p
	return e
}

var builtinEntries = func() map[string]CatalogEntry {
	m := map[string]CatalogEntry{}
	for _, b := range builtin {
		e, err := EntryFromTemplate(b.Template)
		if err != nil {
			panic(fmt.Sprintf("built-in message %s: %v", b.Code, err))
		}
		m[b.Code] = e
	}
	return m
}()

func (c Catalog) lookup(code string) (CatalogEntry, bool) {
	if e, ok := c.Messages[code]; ok {
		return e, true
	}
	return BuiltinEntry(code)
}

func ReadCatalog(path string) (Catalog, error) {
	var c Catalog
	err := readJSON(path, &c)
	return c, err
}

func WriteCatalog(path string, c Catalog) error {
	if c.Messages == nil {
		c.Messages = map[string]CatalogEntry{}
	}
	if c.Titles == nil {
		c.Titles = map[string]string{}
	}
	return writeJSON(path, c)
}

func checkParams(e CatalogEntry, segs []Segment, params map[string]any) error {
	kinds := map[string]string{}
	for n, k := range e.Params {
		kinds[n] = k
	}
	for _, s := range segs {
		if !s.Param {
			continue
		}
		if k, ok := kinds[s.Name]; !ok {
			if s.Kind == "" {
				return fmt.Errorf("parameter %q has no kind", s.Name)
			}
			kinds[s.Name] = s.Kind
		} else if s.Kind != "" && s.Kind != k {
			return fmt.Errorf("parameter %q is %s in the text and %s in params", s.Name, s.Kind, k)
		}
	}
	names := make([]string, 0, len(kinds))
	for n := range kinds {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		v, ok := params[n]
		if !ok {
			return fmt.Errorf("parameter %q is missing", n)
		}
		if err := checkValue(kinds[n], v); err != nil {
			return fmt.Errorf("parameter %q (%s): %w", n, kinds[n], err)
		}
	}
	var extra []string
	for n := range params {
		if _, ok := kinds[n]; !ok {
			extra = append(extra, n)
		}
	}
	if len(extra) > 0 {
		sort.Strings(extra)
		return fmt.Errorf("unexpected parameter %q", strings.Join(extra, ", "))
	}
	return nil
}

func Render(c Catalog, code string, params map[string]any, locale string) (string, error) {
	if locale != "en" {
		return "", fmt.Errorf("locale %q is not supported yet, only \"en\"", locale)
	}
	e, ok := c.lookup(code)
	if !ok {
		return "", fmt.Errorf("code %q is not in the catalog", code)
	}
	segs, err := ParseTemplate(e.EN)
	if err != nil {
		return "", fmt.Errorf("code %q: %w", code, err)
	}
	if err := checkParams(e, segs, params); err != nil {
		return "", fmt.Errorf("code %q: %w", code, err)
	}
	var b strings.Builder
	for _, s := range segs {
		if !s.Param {
			b.WriteString(s.Text)
			continue
		}
		kind := s.Kind
		if kind == "" {
			kind = e.Params[s.Name]
		}
		b.WriteString(formatValue(kind, params[s.Name]))
	}
	return b.String(), nil
}

func Validate(f File, c Catalog) []error {
	var errs []error
	if f.Integrity == IntegrityModified && f.Status != Fail {
		errs = append(errs, fmt.Errorf("integrity is modified, so the status must be fail, not %q", f.Status))
	}
	for _, id := range slices.Sorted(maps.Keys(f.Quality)) {
		if !qualityID.MatchString(id) {
			errs = append(errs, fmt.Errorf("quality has the key %q, which is not Q1 to Q5", id))
		}
		if v := f.Quality[id]; v != "pass" && v != "warn" && v != "fail" {
			errs = append(errs, fmt.Errorf("quality %s is %q, not pass, warn or fail", id, v))
		}
	}
	check := func(stages []Stage, validate func(Requirement, Catalog) error) {
		for _, s := range stages {
			for _, r := range s.Requirements {
				if err := validate(r, c); err != nil {
					errs = append(errs, fmt.Errorf("requirement %s: %w", r.ID, err))
				}
			}
		}
	}
	check(f.IntegrityChecks, validateRequirement)
	check(f.Stages, validateRequirement)
	check(f.AntiCheat, validateCode)
	check(f.Extensions, validateRequirement)
	return errs
}

var qualityID = regexp.MustCompile(`^Q[1-5]$`)

var syntheticID = regexp.MustCompile(`^S[0-9]+\.R0$`)

// R0 is the Requirement rq writes itself when a Stage never reaches the Tester.
var syntheticCodes = []string{"rq.start.not_healthy", "rq.start.oom", "rq.integrity.image_modified", "rq.error.stage_killed"}

func validateCode(r Requirement, c Catalog) error {
	if syntheticID.MatchString(r.ID) && !slices.Contains(syntheticCodes, r.Code) {
		return fmt.Errorf("an R0 Requirement cannot have the code %q", r.Code)
	}
	if r.Status == Pass {
		if r.Code != "" {
			return fmt.Errorf("passes but carries the code %q", r.Code)
		}
		return nil
	}
	if r.Code == "" {
		return fmt.Errorf("status %s has no code", r.Status)
	}
	if _, ok := c.lookup(r.Code); !ok {
		return fmt.Errorf("code %q is not in the catalog", r.Code)
	}
	return nil
}

func validateRequirement(r Requirement, c Catalog) error {
	if err := validateCode(r, c); err != nil || r.Status == Pass {
		return err
	}
	e, _ := c.lookup(r.Code)
	segs, err := ParseTemplate(e.EN)
	if err != nil {
		return fmt.Errorf("code %q: %w", r.Code, err)
	}
	if err := checkParams(e, segs, r.Params); err != nil {
		return fmt.Errorf("code %q: %w", r.Code, err)
	}
	return nil
}
