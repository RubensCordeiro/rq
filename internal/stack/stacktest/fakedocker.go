package stacktest

import (
	"embed"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

//go:embed testdata/*
var canned embed.FS

func Canned(t testing.TB, name string) string {
	t.Helper()
	b, err := canned.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("stacktest: no canned file %q: %v", name, err)
	}
	return string(b)
}

type Reply struct {
	Stdout string
	Stderr string
	Exit   int
}

type DockerCall struct {
	Args  []string
	Dir   string
	Env   map[string]string
	Stdin string
}

type FakeDockerBin struct {
	dir string
}

const script = `#!/bin/sh
d=$(dirname "$0")
n=$(( $(ls "$d/calls" | wc -l) + 1 ))
{
  printf 'dir\t%s\n' "$PWD"
  env | grep -E '^(DOCKER_HOST|DOCKER_CONTEXT|COMPOSE_FILE|COMPOSE_PROJECT_NAME|COMPOSE_PROFILES|RQ_[A-Z_]*)=' | sed 's/^/env\t/'
  for a in "$@"; do printf 'arg\t%s\n' "$a"; done
} > "$d/calls/$n"
[ "$1" = exec ] && case " $* " in *' -i '*) cat > "$d/stdin/$n" ;; esac
key=$1
case $1 in context|system|network) key="${1}_$2" ;; esac
[ "$*" = 'info --format {{json .}}' ] && key=info_json
if [ "$1" = compose ]; then
  shift
  while [ $# -gt 0 ]; do
    case $1 in
      -p|-f|--profile|--progress) shift 2 ;;
      -*) shift ;;
      *) break ;;
    esac
  done
  key="compose_$1"
fi
[ -f "$d/replies/$key.out" ] && cat "$d/replies/$key.out"
[ -f "$d/replies/$key.err" ] && cat "$d/replies/$key.err" >&2
[ -f "$d/replies/$key.code" ] && exit "$(cat "$d/replies/$key.code")"
exit 0
`

func FakeDocker(t testing.TB, replies map[string]Reply) *FakeDockerBin {
	t.Helper()
	dir := t.TempDir()
	for _, sub := range []string{"calls", "replies", "stdin"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	for key, r := range replies {
		write := func(ext, body string) {
			if body == "" {
				return
			}
			if err := os.WriteFile(filepath.Join(dir, "replies", key+ext), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		write(".out", r.Stdout)
		write(".err", r.Stderr)
		if r.Exit != 0 {
			write(".code", strconv.Itoa(r.Exit))
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return &FakeDockerBin{dir: dir}
}

func NoDocker(t testing.TB) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
}

func (f *FakeDockerBin) Calls(t testing.TB) []DockerCall {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(f.dir, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	out := make([]DockerCall, len(entries))
	for i := range entries {
		b, err := os.ReadFile(filepath.Join(f.dir, "calls", strconv.Itoa(i+1)))
		if err != nil {
			t.Fatal(err)
		}
		c := DockerCall{Env: map[string]string{}}
		for _, line := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
			kind, val, _ := strings.Cut(line, "\t")
			switch kind {
			case "dir":
				c.Dir = val
			case "env":
				k, v, _ := strings.Cut(val, "=")
				c.Env[k] = v
			case "arg":
				c.Args = append(c.Args, val)
			}
		}
		in, err := os.ReadFile(filepath.Join(f.dir, "stdin", strconv.Itoa(i+1)))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		c.Stdin = string(in)
		out[i] = c
	}
	return out
}
