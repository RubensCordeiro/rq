package quality

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	SchemaVersion  = 1
	DefaultTimeout = 120
	MaxTimeout     = 300
	MaxFindings    = 20
)

type Status string

const (
	Pass  Status = "pass"
	Warn  Status = "warn"
	Fail  Status = "fail"
	Error Status = "error"
)

var categories = []struct{ ID, Category string }{
	{"Q1", "lint"},
	{"Q2", "types"},
	{"Q3", "complexity"},
	{"Q4", "structure"},
	{"Q5", "tests"},
}

type File struct {
	Schema int     `yaml:"schema"`
	Checks []Check `yaml:"checks"`
}

type Check struct {
	ID       string `yaml:"id"`
	Category string `yaml:"category"`
	Title    string `yaml:"title"`
	Run      string `yaml:"run"`
	WarnExit []int  `yaml:"warn_exit"`
	TimeoutS int    `yaml:"timeout_s"`
}

func Decode(b []byte) (File, error) {
	var f File
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return File{}, err
	}
	for i := range f.Checks {
		if f.Checks[i].TimeoutS == 0 {
			f.Checks[i].TimeoutS = DefaultTimeout
		}
	}
	return f, nil
}

func Validate(f File) []error {
	var errs []error
	if f.Schema != SchemaVersion {
		errs = append(errs, fmt.Errorf("schema must be %d, not %d", SchemaVersion, f.Schema))
	}
	seen := map[string]bool{}
	for i, c := range f.Checks {
		where := fmt.Sprintf("checks[%d]", i)
		if c.ID != "" {
			where += " " + c.ID
		}
		want := ""
		for _, k := range categories {
			if k.ID == c.ID {
				want = k.Category
			}
		}
		switch {
		case want == "":
			errs = append(errs, fmt.Errorf("%s: id must be one of Q1 to Q5", where))
		case seen[c.ID]:
			errs = append(errs, fmt.Errorf("%s: id appears twice", where))
		case c.Category != want:
			errs = append(errs, fmt.Errorf("%s: category must be %q, not %q", where, want, c.Category))
		}
		seen[c.ID] = true
		if strings.TrimSpace(c.Run) == "" {
			errs = append(errs, fmt.Errorf("%s: run is empty", where))
		}
		if c.TimeoutS < 1 || c.TimeoutS > MaxTimeout {
			errs = append(errs, fmt.Errorf("%s: timeout_s must be 1 to %d, not %d", where, MaxTimeout, c.TimeoutS))
		}
		for j, code := range c.WarnExit {
			if code < 0 {
				errs = append(errs, fmt.Errorf("%s: warn_exit has the negative code %d", where, code))
			} else if slices.Index(c.WarnExit, code) != j {
				errs = append(errs, fmt.Errorf("%s: warn_exit repeats the code %d", where, code))
			}
		}
	}
	for _, k := range categories {
		if !seen[k.ID] {
			errs = append(errs, fmt.Errorf("checks: %s (%s) is missing", k.ID, k.Category))
		}
	}
	return errs
}

type Finding struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

var findingLine = regexp.MustCompile(`^(.+?):(\d+):(?:\d+:)?\s*(.*)$`)

func (c Check) Judge(exit int, output, codeDir string) (Status, []Finding) {
	var status Status
	switch {
	case exit == 0:
		status = Pass
	case exit == 126 || exit == 127:
		status = Error
	case slices.Contains(c.WarnExit, exit):
		status = Warn
	default:
		status = Fail
	}
	findings := []Finding{}
	prefix := ""
	if codeDir = strings.TrimPrefix(path.Clean(codeDir), "./"); codeDir != "." && codeDir != "" {
		prefix = codeDir + "/"
	}
	for _, line := range strings.Split(output, "\n") {
		if len(findings) == MaxFindings {
			break
		}
		m := findingLine.FindStringSubmatch(strings.TrimRight(line, "\r"))
		if m == nil {
			continue
		}
		n, err := strconv.Atoi(m[2])
		if err != nil {
			continue
		}
		p := strings.TrimPrefix(strings.TrimPrefix(m[1], "./"), prefix)
		findings = append(findings, Finding{Path: p, Line: n, Text: m[3]})
	}
	return status, findings
}

type Result struct {
	ID       string    `json:"id"`
	Category string    `json:"category"`
	Title    string    `json:"title"`
	Status   Status    `json:"status"`
	Findings []Finding `json:"findings"`
}

type Report struct {
	Schema       int      `json:"schema"`
	RepoTreeHash string   `json:"repo_tree_hash"`
	StartedAt    string   `json:"started_at"`
	Checks       []Result `json:"checks"`
}

func (r Report) Map() map[string]string {
	m := make(map[string]string, len(r.Checks))
	for _, c := range r.Checks {
		s := c.Status
		if s == Error {
			s = Fail
		}
		m[c.ID] = string(s)
	}
	return m
}

func (r Report) Marshal() ([]byte, error) {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}
