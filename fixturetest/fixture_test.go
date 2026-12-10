package fixturetest_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit/results"
)

const questDir = "../testdata/fixture-quest"

var (
	buildOnce sync.Once
	testerBin string
	buildErr  error
)

func tester(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "rq-fixture-tester-")
		if err != nil {
			buildErr = err
			return
		}
		testerBin = filepath.Join(dir, "tester")
		cmd := exec.Command("go", "build", "-o", testerBin, "./testdata/fixture-quest/challenge/tester")
		cmd.Dir = ".."
		out, err := cmd.CombinedOutput()
		if err != nil {
			buildErr = fmt.Errorf("build tester: %w\n%s", err, out)
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return testerBin
}

func TestMain(m *testing.M) {
	code := m.Run()
	if testerBin != "" {
		_ = os.RemoveAll(filepath.Dir(testerBin))
	}
	os.Exit(code)
}

func run(t *testing.T, app http.Handler, stages string) (int, results.Part) {
	t.Helper()
	bin := tester(t)
	srv := httptest.NewServer(app)
	t.Cleanup(srv.Close)
	out := t.TempDir()
	cmd := exec.Command(bin)
	cmd.Env = []string{"RQ_APP_URL=" + srv.URL, "RQ_STAGES=" + stages, "RQ_SEED=s", "RQ_NONCE=n", "RQ_OUT=" + out}
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	p, err := results.ReadPart(out)
	if err != nil {
		t.Fatal(err)
	}
	return code, p
}

func notFound() http.Handler { return http.NotFoundHandler() }

func counter() http.Handler {
	var mu sync.Mutex
	n := 0
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("GET /count", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]int{"count": n})
	})
	mux.HandleFunc("POST /hit", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		n++
		_ = json.NewEncoder(w).Encode(map[string]int{"count": n})
	})
	return mux
}

func statuses(p results.Part) map[string]results.Status {
	m := map[string]results.Status{}
	for _, s := range p.Stages {
		for _, r := range s.Requirements {
			m[r.ID] = r.Status
		}
	}
	return m
}

func TestStarterFailsS1R1AndS1R2WithReturnedStatus404(t *testing.T) {
	code, p := run(t, notFound(), "S1")
	if code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	st := statuses(p)
	if st["S1.R1"] != results.Fail || st["S1.R2"] != results.Fail {
		t.Fatalf("statuses: %v", st)
	}
	msg := p.Stages[0].Requirements[0].Message
	if msg != "GET /health returned 404, expected 200" {
		t.Fatalf("message %q", msg)
	}
}

func TestReferenceSolutionPassesAllFourRequirements(t *testing.T) {
	code, p := run(t, counter(), "S1,S2")
	if code != 0 || p.Status != results.Pass {
		t.Fatalf("exit %d status %q", code, p.Status)
	}
	st := statuses(p)
	for _, id := range []string{"S1.R1", "S1.R2", "S2.R1", "S2.R2"} {
		if st[id] != results.Pass {
			t.Fatalf("%s is %q", id, st[id])
		}
	}
}

func TestStageTwoAloneFailsAgainstTheStarter(t *testing.T) {
	code, p := run(t, notFound(), "S2")
	if code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	st := statuses(p)
	if st["S2.R1"] != results.Fail {
		t.Fatalf("statuses: %v", st)
	}
}

func TestCountThatDoesNotRiseByThreeFailsS2R2(t *testing.T) {
	var mu sync.Mutex
	n := 0
	mux := http.NewServeMux()
	mux.HandleFunc("GET /count", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]int{"count": n})
	})
	mux.HandleFunc("POST /hit", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		n += 2
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]int{"count": n})
	})
	_, p := run(t, mux, "S2")
	st := statuses(p)
	if st["S2.R1"] != results.Pass || st["S2.R2"] != results.Fail {
		t.Fatalf("statuses: %v", st)
	}
	if got := p.Stages[0].Requirements[1].Message; !strings.Contains(got, "rose by 6, expected 3") {
		t.Fatalf("message %q", got)
	}
}

func TestCountThatIsNotAnIntegerFailsS1R2(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {})
	mux.HandleFunc("GET /count", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"count": "two"}`)) })
	_, p := run(t, mux, "S1")
	st := statuses(p)
	if st["S1.R1"] != results.Pass || st["S1.R2"] != results.Fail {
		t.Fatalf("statuses: %v", st)
	}
}

func TestCommittedMessageCatalogEqualsTheTesterCatalogOutput(t *testing.T) {
	cmd := exec.Command(tester(t), "catalog")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join(questDir, "challenge", "tester", "messages.en.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), want) {
		t.Fatalf("messages.en.json is out of date: run `make fixture-catalog`\nwant:\n%s\ngot:\n%s", out.String(), want)
	}
}

func TestEmbeddedManifestEqualsTheKitChallengeFile(t *testing.T) {
	kit, err := os.ReadFile(filepath.Join(questDir, "challenge", "challenge.yml"))
	if err != nil {
		t.Fatal(err)
	}
	embedded, err := os.ReadFile(filepath.Join(questDir, "challenge", "tester", "challenge.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(kit, embedded) {
		t.Fatal("tester/challenge.yml differs from challenge/challenge.yml: run `make fixture-catalog`")
	}
}
