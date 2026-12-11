package stack_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/internal/practice"
	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
)

const labQuestYml = `id: fixture/lab
sandbox:
  kind: lab
lab:
  subnet: 10.77.0.0/24
  machines:
    box: {ip: 10.77.0.10, mem: 512m}
    datasrv: {ip: 10.77.0.11, mem: 128m}
`

func questWith(t *testing.T, engine stack.Engine, files map[string]string) (stack.Stack, string) {
	t.Helper()
	repo := practice.Repo{Dir: t.TempDir()}
	quest := repo.QuestFolder("fixture/lab")
	for name, body := range files {
		path := filepath.Join(quest.Dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := stack.NewStack(engine, repo, quest)
	s.UID, s.GID = 501, 20
	return s, filepath.Join(repo.Dir, ".rq", "keys", "fixture-lab")
}

func TestLabEnvHasTheKeysFolderTheUserAndTheSudoListOfEachDoorMachine(t *testing.T) {
	s, keys := questWith(t, &stacktest.Fake{}, map[string]string{
		"quest.yml":               doorsQuestYml,
		"challenge/challenge.yml": "id: fixture/lab\nexec_as:\n  datasrv: [root]\n",
	})

	got, err := s.ComposeEnv()
	if err != nil {
		t.Fatal(err)
	}

	want := []string{
		"RQ_KEYS_DIR=" + keys,
		"RQ_UID=501",
		"RQ_GID=20",
		"RQ_TESTER_SUDO_BOX=player",
		"RQ_TESTER_SUDO_DATASRV=player,root",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("env\n got %q\nwant %q", got, want)
	}
}

func TestLabEnvGivesATestablePeerPlayerOnlyUnlessExecAsListsRoot(t *testing.T) {
	for _, execAs := range []string{"", "exec_as:\n  box: [player]\n", "exec_as:\n  datasrv: [player]\n"} {
		s, _ := questWith(t, &stacktest.Fake{}, map[string]string{
			"quest.yml":               doorsQuestYml,
			"challenge/challenge.yml": "id: fixture/lab\n" + execAs,
		})

		got, err := s.ComposeEnv()
		if err != nil {
			t.Fatal(err)
		}

		want := []string{"RQ_TESTER_SUDO_BOX=player", "RQ_TESTER_SUDO_DATASRV=player"}
		if len(got) != 5 || !reflect.DeepEqual(got[3:], want) {
			t.Errorf("%q: got %q, want it to end with %q", execAs, got, want)
		}
	}
}

func TestLabEnvIsEmptyForAServicesQuest(t *testing.T) {
	s, _ := questWith(t, &stacktest.Fake{}, map[string]string{
		"quest.yml":               "id: fixture/lab\nsandbox:\n  kind: services\nservices: [db]\n",
		"challenge/challenge.yml": "id: fixture/lab\n",
	})

	got, err := s.ComposeEnv()

	if err != nil || len(got) != 0 {
		t.Errorf("want no variables, got %q, %v", got, err)
	}
}

func TestLabEnvOfALabWithoutAChallengeGivesPlayerOnly(t *testing.T) {
	s, _ := questWith(t, &stacktest.Fake{}, map[string]string{"quest.yml": doorsQuestYml})

	got, err := s.ComposeEnv()
	if err != nil {
		t.Fatal(err)
	}

	want := []string{"RQ_TESTER_SUDO_BOX=player", "RQ_TESTER_SUDO_DATASRV=player"}
	if len(got) != 5 || !reflect.DeepEqual(got[3:], want) {
		t.Errorf("got %q, want it to end with %q", got, want)
	}
}

func TestLabEnvReachesTheComposeChildAndVerbosePrintsTheKeysFolder(t *testing.T) {
	docker := stacktest.FakeDocker(t, nil)
	p := project(t)
	p.Env = []string{"RQ_KEYS_DIR=/my repo/.rq/keys/fixture-lab", "RQ_UID=501"}
	var verbose bytes.Buffer

	if err := stack.NewCLI(os.Environ(), &verbose).Up(context.Background(), p, stack.UpOpts{}); err != nil {
		t.Fatal(err)
	}

	env := docker.Calls(t)[0].Env
	if env["RQ_KEYS_DIR"] != "/my repo/.rq/keys/fixture-lab" || env["RQ_UID"] != "501" {
		t.Errorf("child environment: %v", env)
	}
	if want := "RQ_KEYS_DIR='/my repo/.rq/keys/fixture-lab' RQ_UID=501 docker compose -p rq-demo"; !strings.HasPrefix(verbose.String(), want) {
		t.Errorf("verbose line %q, want it to start %q", verbose.String(), want)
	}
}

func TestLabEnvOfThePlayersShellNeverReachesTheComposeChild(t *testing.T) {
	docker := stacktest.FakeDocker(t, nil)
	environ := append(os.Environ(), "RQ_KEYS_DIR=/stale", "RQ_UID=0", "RQ_GID=0", "RQ_TESTER_SUDO_BOX=root")

	if err := stack.NewCLI(environ, nil).Up(context.Background(), project(t), stack.UpOpts{}); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"RQ_KEYS_DIR", "RQ_UID", "RQ_GID", "RQ_TESTER_SUDO_BOX"} {
		if value, ok := docker.Calls(t)[0].Env[name]; ok {
			t.Errorf("a services Quest got %s=%s", name, value)
		}
	}
}
