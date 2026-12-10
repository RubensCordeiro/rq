package practice

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func newRepo(t *testing.T) Repo {
	t.Helper()
	r, _, err := Init(t.TempDir(), "python-fastapi", func(string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func startQuest(t *testing.T, r Repo, id string) Quest {
	t.Helper()
	q := r.QuestFolder(id)
	if err := os.MkdirAll(filepath.Join(q.Dir, "challenge"), 0o755); err != nil {
		t.Fatal(err)
	}
	return q
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readState(t *testing.T, r Repo) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(r.Dir, ".rq", "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func isPlayerError(err error) bool {
	var pe *PlayerError
	return errors.As(err, &pe)
}

func TestUnknownStateKeysSurviveAnUpdateAtBothLevels(t *testing.T) {
	r := newRepo(t)
	writeFile(t, filepath.Join(r.Dir, ".rq", "state.json"),
		`{"keep":"me","quests":{"a/b":{"image_hash":"x","challenge_version":"1.0.0"}}}`)

	err := r.UpdateState(func(s *State) {
		s.Quest("a/b").RecordRun("1.0.0", map[string]string{"S1": "pass"}, LastRun{Nonce: "n", Status: "pass"})
	})
	if err != nil {
		t.Fatal(err)
	}

	m := readState(t, r)
	q := m["quests"].(map[string]any)["a/b"].(map[string]any)
	if m["keep"] != "me" || q["image_hash"] != "x" || q["last_run"] == nil {
		t.Fatalf("state %v", m)
	}
}

func TestInstallThenRunKeepsBothWritersFields(t *testing.T) {
	r := newRepo(t)
	if err := r.UpdateState(func(s *State) {
		s.ActiveQuest = "a/b"
		s.Quest("a/b").Installed("sha", "1.0.0")
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.UpdateState(func(s *State) {
		s.Quest("a/b").RecordRun("1.0.0", map[string]string{"S1": "pass", "S2": "fail"}, LastRun{Nonce: "n"})
	}); err != nil {
		t.Fatal(err)
	}

	s, err := r.State()
	if err != nil {
		t.Fatal(err)
	}
	q := s.Quests["a/b"]
	if s.ActiveQuest != "a/b" || q.KitSHA256 != "sha" || !maps.Equal(q.Stages, map[string]string{"S1": "pass", "S2": "fail"}) || q.LastRun.Nonce != "n" {
		t.Fatalf("state %+v quest %+v", s, q)
	}
}

func TestRecordRunKeepsEarlierResultsOnlyForTheSameChallengeVersion(t *testing.T) {
	q := &QuestState{}
	q.RecordRun("1.0.0", map[string]string{"S1": "pass"}, LastRun{})
	q.RecordRun("1.0.0", map[string]string{"S3": "pass"}, LastRun{})
	if want := map[string]string{"S1": "pass", "S3": "pass"}; !maps.Equal(q.Stages, want) {
		t.Fatalf("same version: %v", q.Stages)
	}
	q.RecordRun("1.0.0", map[string]string{"S1": "fail"}, LastRun{})
	if want := map[string]string{"S1": "fail", "S3": "pass"}; !maps.Equal(q.Stages, want) {
		t.Fatalf("the latest result should win: %v", q.Stages)
	}
	q.RecordRun("2.0.0", map[string]string{"S2": "pass"}, LastRun{})
	if want := map[string]string{"S2": "pass"}; !maps.Equal(q.Stages, want) {
		t.Fatalf("new version: %v", q.Stages)
	}
}

func TestInstallingANewChallengeVersionClearsTheStageResults(t *testing.T) {
	q := &QuestState{}
	q.RecordRun("1.0.0", map[string]string{"S1": "pass"}, LastRun{})
	q.Installed("sha1", "1.0.0")
	if want := map[string]string{"S1": "pass"}; !maps.Equal(q.Stages, want) {
		t.Fatalf("same version should keep results: %v", q.Stages)
	}
	q.Installed("sha2", "2.0.0")
	if q.Stages != nil {
		t.Fatalf("new version should clear results: %v", q.Stages)
	}
}

func TestABrokenStateFileIsAFaultNotAPlayerError(t *testing.T) {
	r := newRepo(t)
	writeFile(t, filepath.Join(r.Dir, ".rq", "state.json"), `{"active_quest": 3}`)
	_, err := r.State()
	if err == nil || isPlayerError(err) {
		t.Fatalf("err %v", err)
	}
	if err := r.UpdateState(func(*State) {}); err == nil {
		t.Fatal("update should refuse to overwrite a broken file")
	}
}

func TestAddManagedReplacesTheSamePathAndUndoRestoresTheOldFile(t *testing.T) {
	r := newRepo(t)
	before, _ := os.ReadFile(filepath.Join(r.Dir, ".rq", "manifest.json"))

	undo, err := r.AddManaged([]ManifestFile{
		{Path: "ruff.toml", SHA256: "new", Owner: OwnerManaged},
		{Path: "quests/a-b/x", SHA256: "x", Owner: OwnerManaged},
	})
	if err != nil {
		t.Fatal(err)
	}
	var m manifest
	data, _ := os.ReadFile(filepath.Join(r.Dir, ".rq", "manifest.json"))
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Files) != 2 || m.Files[0].Path != "quests/a-b/x" || m.Files[1].SHA256 != "new" {
		t.Fatalf("manifest %+v", m)
	}

	undo()
	after, _ := os.ReadFile(filepath.Join(r.Dir, ".rq", "manifest.json"))
	if string(after) != string(before) {
		t.Fatalf("undo left:\n%s", after)
	}
}

func TestUndoRemovesAManifestThatDidNotExist(t *testing.T) {
	r := Repo{Dir: t.TempDir()}
	undo, err := r.AddManaged([]ManifestFile{{Path: "a", SHA256: "x", Owner: OwnerManaged}})
	if err != nil {
		t.Fatal(err)
	}
	undo()
	if _, err := os.Stat(filepath.Join(r.Dir, ".rq", "manifest.json")); !os.IsNotExist(err) {
		t.Fatalf("manifest should be gone: %v", err)
	}
}

func TestResolveQuestPrefersTheFlagThenTheFolderThenActiveQuest(t *testing.T) {
	r := newRepo(t)
	a := startQuest(t, r, "realm/a")
	startQuest(t, r, "realm/b")
	writeFile(t, filepath.Join(r.Dir, ".rq", "state.json"), `{"active_quest":"realm/b"}`)

	cases := []struct {
		explicit, cwd, want string
	}{
		{"realm/a", filepath.Join(r.Dir, "quests", "realm-b"), "realm-a"},
		{"", filepath.Join(a.Dir, "challenge"), "realm-a"},
		{"", r.Dir, "realm-b"},
	}
	for _, c := range cases {
		q, err := r.ResolveQuest(c.explicit, c.cwd)
		if err != nil || q.Folder != c.want {
			t.Errorf("ResolveQuest(%q, %q) = %q, %v; want %q", c.explicit, c.cwd, q.Folder, err, c.want)
		}
	}
}

func TestResolveQuestRefusesAQuestThatIsNotStarted(t *testing.T) {
	r := newRepo(t)
	if _, err := r.ResolveQuest("realm/x", r.Dir); !isPlayerError(err) {
		t.Fatalf("not started: %v", err)
	}
	if _, err := r.ResolveQuest("", r.Dir); !isPlayerError(err) {
		t.Fatalf("nothing chosen: %v", err)
	}
}

func TestFindWalksUpToTheFolderWithRqYml(t *testing.T) {
	r := newRepo(t)
	deep := filepath.Join(r.Dir, "quests", "x", "y")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := Find(deep, "")
	if err != nil || got.Dir != r.Dir {
		t.Fatalf("Find = %q, %v", got.Dir, err)
	}
	if _, err := Find(t.TempDir(), ""); !isPlayerError(err) {
		t.Fatalf("outside a repo: %v", err)
	}
}

func TestInitRefusesAnExistingPracticeRepo(t *testing.T) {
	r := newRepo(t)
	if _, _, err := Init(r.Dir, "python-fastapi", func(string) error { return nil }); !isPlayerError(err) {
		t.Fatalf("err %v", err)
	}
}

func TestEnqueueRefusesANonceThatIsAPath(t *testing.T) {
	r := newRepo(t)
	if _, err := r.Enqueue("../x", []byte("{}")); err == nil {
		t.Fatal("a nonce with a slash should be refused")
	}
	dest, err := r.Enqueue("abc", []byte("{}"))
	if err != nil || !slices.Contains(r.Outbox(), dest) {
		t.Fatalf("dest %q err %v outbox %v", dest, err, r.Outbox())
	}
}
