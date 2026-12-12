package quality_test

import (
	"encoding/json"
	"fmt"
	"github.com/RubensCordeiro/rq/rqkit/schemas"
	"os"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit/quality"
)

const sample = "../testdata/quality/quality.yml"

func load(t *testing.T, path string) quality.File {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := quality.Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestValidate(t *testing.T) {
	t.Run("sample validates", func(t *testing.T) {
		f := load(t, sample)
		if errs := quality.Validate(f); len(errs) != 0 {
			t.Fatalf("%v", errs)
		}
		if f.Checks[0].TimeoutS != 120 || f.Checks[1].TimeoutS != 200 {
			t.Errorf("timeouts %d %d", f.Checks[0].TimeoutS, f.Checks[1].TimeoutS)
		}
	})
	t.Run("four checks refused", func(t *testing.T) {
		f := load(t, sample)
		f.Checks = f.Checks[:4]
		expectError(t, quality.Validate(f), "Q5")
	})
	t.Run("repeated id refused", func(t *testing.T) {
		f := load(t, sample)
		f.Checks[4] = f.Checks[0]
		expectError(t, quality.Validate(f), "Q1")
	})
	t.Run("Q2 with category lint refused", func(t *testing.T) {
		f := load(t, sample)
		f.Checks[1].Category = "lint"
		expectError(t, quality.Validate(f), "Q2")
	})
	t.Run("empty run refused", func(t *testing.T) {
		f := load(t, sample)
		f.Checks[2].Run = " "
		expectError(t, quality.Validate(f), "Q3")
	})
	t.Run("negative warn_exit refused", func(t *testing.T) {
		f := load(t, sample)
		f.Checks[1].WarnExit = []int{-1}
		expectError(t, quality.Validate(f), "warn_exit")
	})
	t.Run("repeated warn_exit refused", func(t *testing.T) {
		f := load(t, sample)
		f.Checks[1].WarnExit = []int{1, 1}
		expectError(t, quality.Validate(f), "warn_exit")
	})
	t.Run("timeout over 300 refused", func(t *testing.T) {
		f := load(t, sample)
		f.Checks[1].TimeoutS = 301
		expectError(t, quality.Validate(f), "timeout_s")
	})
	t.Run("wrong schema refused", func(t *testing.T) {
		f := load(t, sample)
		f.Schema = 2
		expectError(t, quality.Validate(f), "schema")
	})
}

func TestDecode(t *testing.T) {
	t.Run("unknown field refused with its name", func(t *testing.T) {
		b, _ := os.ReadFile(sample)
		_, err := quality.Decode([]byte(strings.Replace(string(b), "title: Lint", "title: Lint\n    colour: red", 1)))
		if err == nil || !strings.Contains(err.Error(), "colour") {
			t.Fatalf("got %v", err)
		}
	})
}

func expectError(t *testing.T, errs []error, want string) {
	t.Helper()
	if len(errs) == 0 {
		t.Fatalf("want an error mentioning %q, got none", want)
	}
	if !strings.Contains(fmt.Sprint(errs), want) {
		t.Fatalf("want an error mentioning %q, got %v", want, errs)
	}
}

func TestJudge(t *testing.T) {
	c := quality.Check{WarnExit: []int{2}}
	cases := []struct {
		name string
		exit int
		want quality.Status
	}{
		{"exit 0 is pass", 0, quality.Pass},
		{"listed exit is warn", 2, quality.Warn},
		{"other exit is fail", 1, quality.Fail},
		{"exit 127 is error", 127, quality.Error},
		{"exit 126 is error", 126, quality.Error},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := c.Judge(tc.exit, "", ""); got != tc.want {
				t.Errorf("got %q", got)
			}
		})
	}

	t.Run("ruff lines become findings", func(t *testing.T) {
		out := "./app/main.py:12:5: F401 `os` imported but unused\napp/db.py:3: E501 line too long\nFound 2 errors.\n"
		_, got := c.Judge(1, out, "")
		want := []quality.Finding{
			{Path: "app/main.py", Line: 12, Text: "F401 `os` imported but unused"},
			{Path: "app/db.py", Line: 3, Text: "E501 line too long"},
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("got %v", got)
		}
	})
	t.Run("code folder prefix is removed", func(t *testing.T) {
		_, got := c.Judge(1, "./code/app/main.py:1: bad\ncode/x.py:2: bad", "code")
		if len(got) != 2 || got[0].Path != "app/main.py" || got[1].Path != "x.py" {
			t.Errorf("got %v", got)
		}
	})
	t.Run("findings cut at 20", func(t *testing.T) {
		var b strings.Builder
		for i := 1; i <= 25; i++ {
			fmt.Fprintf(&b, "a.py:%d: bad\n", i)
		}
		_, got := c.Judge(1, b.String(), "")
		if len(got) != 20 || got[19].Line != 20 {
			t.Errorf("got %d findings", len(got))
		}
	})
	t.Run("no findings is an empty list", func(t *testing.T) {
		if _, got := c.Judge(0, "all good", ""); got == nil || len(got) != 0 {
			t.Errorf("got %#v", got)
		}
	})
}

func TestReportMap(t *testing.T) {
	r := quality.Report{Checks: []quality.Result{
		{ID: "Q1", Status: quality.Pass},
		{ID: "Q2", Status: quality.Warn},
		{ID: "Q3", Status: quality.Fail},
		{ID: "Q4", Status: quality.Error},
	}}
	got := r.Map()
	if got["Q1"] != "pass" || got["Q2"] != "warn" || got["Q3"] != "fail" || got["Q4"] != "fail" || len(got) != 4 {
		t.Errorf("got %v", got)
	}
}

func TestReportMarshalMatchesItsSchema(t *testing.T) {
	b, err := os.ReadFile("../testdata/quality/report.json")
	if err != nil {
		t.Fatal(err)
	}
	var r quality.Report
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	out, err := r.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := schemas.Check(schemas.QualityReport, out); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}
