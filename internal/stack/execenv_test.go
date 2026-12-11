package stack_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
)

func TestRQExecListsTheTestablePeersWithTheAsListFromExecAs(t *testing.T) {
	s, _ := questWith(t, &stacktest.Fake{}, map[string]string{
		"quest.yml":               doorsQuestYml,
		"challenge/challenge.yml": "id: fixture/lab\nexec_as:\n  datasrv: [root]\n",
	})

	raw, err := s.ExecEnv()
	if err != nil {
		t.Fatal(err)
	}

	var got any
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	want := map[string]any{
		"key_file":         "/run/rq/keys/tester",
		"known_hosts_file": "/run/rq/keys/known_hosts",
		"machines": map[string]any{
			"box":     map[string]any{"host": "box", "port": float64(2222), "user": "tester", "as": []any{"player"}},
			"datasrv": map[string]any{"host": "datasrv", "port": float64(2222), "user": "tester", "as": []any{"player", "root"}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("RQ_EXEC\n got %v\nwant %v", got, want)
	}
}
