package rqfacts_test

import (
	"os"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/rqfacts"
)

func goldenManifest(facts, probes string) string {
	return "id: demo\nchallenge_version: 1.0.0\nkind: challenge\nchannels: [facts]\nstages:\n  - id: S1\n    facts: [" + facts + "]\n    probes: [" + probes + "]\n"
}

func golden(t *testing.T, name string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return factsEnv(t, string(raw))
}

func runGolden(t *testing.T, name, facts, probes string, check func(t *rqkit.T)) results.Part {
	t.Helper()
	code, p := run(t, goldenManifest(facts, probes), golden(t, name), check)
	if code != 0 {
		t.Fatalf("exit %d, requirement %+v", code, p.Stages[0].Requirements[0])
	}
	return p
}

func TestInspectDecodesTheContainerAndImageFieldsOfTheGoldenFile(t *testing.T) {
	var got rqfacts.Inspect
	runGolden(t, "inspect.json", "inspect", "", func(t *rqkit.T) {
		got = rqfacts.Collector[rqfacts.Inspect](t, "inspect")
	})
	c := got.Containers[0]
	if c.Name != "rq-try-hello-hello-1" || c.Service != "hello" || c.User != "65532" || !c.ReadOnlyRootFS || c.Privileged {
		t.Fatalf("container %+v", c)
	}
	if c.RestartPolicy != "unless-stopped" || c.RestartCount != 2 || c.MemLimitBytes != 268435456 || c.NanoCPUs != 500000000 || c.PidsLimit != 100 {
		t.Fatalf("limits %+v", c)
	}
	if c.Ports[0].Container != 8080 || c.Ports[0].Proto != "tcp" || c.Ports[0].HostIP != "127.0.0.1" || c.Ports[0].HostPort != 18080 {
		t.Fatalf("ports %+v", c.Ports)
	}
	if m := c.Mounts[0]; m.Type != "volume" || m.Source != "data" || m.Destination != "/data" || !m.RW {
		t.Fatalf("mounts %+v", c.Mounts)
	}
	if c.State.Status != "running" || c.State.StartedAt != "2026-12-01T10:00:00Z" || c.StopTimeoutS != 10 || c.Entrypoint[0] != "/app" || c.Cmd[0] != "serve" {
		t.Fatalf("state %+v", c)
	}
	if c.CapDrop[0] != "ALL" || c.CapAdd[0] != "NET_BIND_SERVICE" || c.SecurityOpt[0] != "no-new-privileges" || c.EnvKeys[1] != "PORT" || c.Networks[0] != "rq-try-hello_default" {
		t.Fatalf("lists %+v", c)
	}
	i := got.Images[0]
	if i.ID != "sha256:1111" || i.Tags[0] != "rq-try-hello:latest" || i.SizeBytes != 12582912 || i.User != "65532" || i.Architecture != "arm64" || i.ExposedPorts[0] != "8080/tcp" {
		t.Fatalf("image %+v", i)
	}
	if got.Networks[0].Name != "rq-try-hello_default" || got.Volumes[0].Name != "rq-try-hello_data" {
		t.Fatalf("networks %+v volumes %+v", got.Networks, got.Volumes)
	}
}

func inspectOf(t *testing.T) rqfacts.Inspect {
	t.Helper()
	var got rqfacts.Inspect
	runGolden(t, "inspect.json", "inspect", "", func(t *rqkit.T) {
		got = rqfacts.Collector[rqfacts.Inspect](t, "inspect")
	})
	return got
}

func TestContainerFindsAServiceAndReportsAMissingOne(t *testing.T) {
	in := inspectOf(t)
	c, ok := in.Container("hello")
	if !ok || c.Name != "rq-try-hello-hello-1" {
		t.Fatalf("hello: %+v %v", c, ok)
	}
	if c, ok := in.Container("db"); ok || c.Name != "" {
		t.Fatalf("db: %+v %v", c, ok)
	}
}

func TestImageFindsATagOrAnIDAndReportsAMissingOne(t *testing.T) {
	in := inspectOf(t)
	for _, key := range []string{"rq-try-hello", "rq-try-hello:latest", "sha256:1111"} {
		if im, ok := in.Image(key); !ok || im.SizeBytes != 12582912 {
			t.Fatalf("%s: %+v %v", key, im, ok)
		}
	}
	if _, ok := in.Image("other"); ok {
		t.Fatal("other was found")
	}
}
