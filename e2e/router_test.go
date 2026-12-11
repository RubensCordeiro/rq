//go:build e2e

package e2e_test

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	routerImage = "rq-router:local"
	holdBack    = 2500 * time.Millisecond
)

type routerLab struct {
	router, client, server string
	serverIP               string
}

func startRouter(t *testing.T, args ...string) string {
	t.Helper()
	name := randomName(t)
	t.Cleanup(func() { docker(t, ".", nil, "rm", "-f", name) })
	run := append([]string{"run", "-d", "--init", "--name", name, "--cap-add", "NET_ADMIN", "--sysctl", "net.ipv4.ip_forward=1"}, args...)
	if out, code := docker(t, ".", nil, append(run, routerImage)...); code != 0 {
		t.Fatalf("docker run: exit %d: %s", code, out)
	}
	return name
}

func startRouterWithDoor(t *testing.T, sudo string, args ...string) string {
	t.Helper()
	private, public := newKey(t)
	name := startRouter(t, append(append(withKey(public), "-e", "RQ_TESTER_SUDO="+sudo), args...)...)
	waitReady(t, name)
	giveKey(t, name, private)
	return name
}

func mustDocker(t *testing.T, args ...string) string {
	t.Helper()
	out, code := docker(t, ".", nil, args...)
	if code != 0 {
		t.Fatalf("docker %v: exit %d: %s", args, code, out)
	}
	return strings.TrimSpace(out)
}

func newRouterLab(t *testing.T) routerLab {
	t.Helper()
	l := routerLab{}
	n1, n2 := randomName(t), randomName(t)
	for _, n := range []string{n1, n2} {
		mustDocker(t, "network", "create", "--internal", n)
		t.Cleanup(func() { docker(t, ".", nil, "network", "rm", n) })
	}
	endpoint := func(network string) string {
		name := randomName(t)
		t.Cleanup(func() { docker(t, ".", nil, "rm", "-f", name) })
		mustDocker(t, "run", "-d", "--init", "--cap-add", "NET_ADMIN", "--name", name, "--network", network, boxImage)
		waitReady(t, name)
		return name
	}
	l.client, l.server = endpoint(n1), endpoint(n2)
	l.router = startRouterWithDoor(t, "player,root", "--network", n1)
	mustDocker(t, "network", "connect", n2, l.router)
	networkField := func(network, container, f string) string {
		return mustDocker(t, "inspect", container, "--format", fmt.Sprintf(`{{(index .NetworkSettings.Networks "%s").%s}}`, network, f))
	}
	subnet := func(network string) string {
		return mustDocker(t, "network", "inspect", network, "--format", "{{(index .IPAM.Config 0).Subnet}}")
	}
	mustInBox(t, l.client, "ip route add "+subnet(n2)+" via "+networkField(n1, l.router, "IPAddress"))
	mustInBox(t, l.server, "ip route add "+subnet(n1)+" via "+networkField(n2, l.router, "IPAddress"))
	l.serverIP = networkField(n2, l.server, "IPAddress")
	mustDocker(t, "exec", "-d", l.server, "python3", "-m", "http.server", "8080", "--bind", "0.0.0.0")
	waitListening(t, l.server, "8080", true)
	return l
}

func probe(t *testing.T, from, to string) (code int, took time.Duration) {
	t.Helper()
	start := time.Now()
	_, c := inBox(t, from, "nc -z -w 3 "+to+" 8080")
	return c, time.Since(start)
}

func (l routerLab) asTester(t *testing.T, script string) {
	t.Helper()
	mustInBox(t, l.router, login+"'"+script+"'")
}

func waitReadyAgain(t *testing.T, name, before string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		if now, code := inBox(t, name, "stat -c %y /run/rq/ready"); code == 0 && now != before {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s did not turn ready again", name)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestRouterImageUsesTheCommittedBackend(t *testing.T) {
	out := mustDocker(t, "run", "--rm", routerImage, "iptables", "--version")
	want := map[string]string{"nft": "(nf_tables)", "legacy": "(legacy)"}[committedBackend(t)]
	if want == "" || !strings.HasSuffix(out, want) {
		t.Errorf("iptables --version: %q, want it to end with %q", out, want)
	}
}

func dependencyClosure(t *testing.T, pkg string) string {
	t.Helper()
	script := `want=` + pkg + `; seen=" "
while [ -n "$want" ]; do
  set -- $want; p=$1; shift; want="$*"
  case "$seen" in *" $p "*) continue;; esac
  seen="$seen$p "
  want="$want $(dpkg-query -W -f '${Pre-Depends},${Depends}' $p | tr ',|' '  ' | sed 's/([^)]*)//g')"
done
echo $seen`
	return mustDocker(t, "run", "--rm", "--entrypoint", "bash", routerImage, "-c", script)
}

func TestRouterImageHoldsNoPackageBeyondTheBoxPlusIptables(t *testing.T) {
	list := func(image string) map[string]bool {
		out := mustDocker(t, "run", "--rm", "--entrypoint", "dpkg-query", image, "-W", "-f", "${Package}\n")
		set := map[string]bool{}
		for _, p := range strings.Fields(out) {
			set[p] = true
		}
		return set
	}
	box, router := list(boxImage), list(routerImage)
	if !router["iptables"] {
		t.Fatal("iptables is not installed")
	}
	for p := range box {
		if !router[p] {
			t.Errorf("the router lost %s", p)
		}
	}
	var added []string
	for p := range router {
		if !box[p] {
			added = append(added, p)
		}
	}
	deps := dependencyClosure(t, "iptables")
	closure := map[string]bool{}
	for _, p := range strings.Fields(deps) {
		closure[p] = true
	}
	for _, p := range added {
		if !closure[p] {
			t.Errorf("%s is in the router but is not iptables or one of its dependencies", p)
		}
	}
}

func TestRouterTesterCanListForwardRulesAsRootOnlyWhenAllowed(t *testing.T) {
	name := startRouterWithDoor(t, "player,root")
	if out := mustInBox(t, name, login+"sudo -n iptables -S FORWARD"); !strings.Contains(out, "-P FORWARD") {
		t.Errorf("iptables -S FORWARD: %q", out)
	}

	name = startRouterWithDoor(t, "player")
	out, code := inBox(t, name, login+"sudo -n iptables -S FORWARD")
	if code == 0 || !strings.Contains(out, "sudo: ") {
		t.Errorf("want sudo to refuse the tester, got exit %d: %s", code, out)
	}
}

func TestRouterForwardsATCPConnectionInBothDirections(t *testing.T) {
	l := newRouterLab(t)
	if code, _ := probe(t, l.client, l.serverIP); code != 0 {
		t.Errorf("client to server: exit %d", code)
	}
	clientIP := strings.Fields(mustInBox(t, l.client, "hostname -i"))[0]
	mustDocker(t, "exec", "-d", l.client, "python3", "-m", "http.server", "8081", "--bind", "0.0.0.0")
	waitListening(t, l.client, "8081", true)
	if _, code := inBox(t, l.server, "nc -z -w 3 "+clientIP+" 8081"); code != 0 {
		t.Errorf("server to client: exit %d", code)
	}
}

func TestRouterDropGivesATimeoutRejectFailsAtOnceAndAFlushBringsTheConnectionBack(t *testing.T) {
	l := newRouterLab(t)
	l.asTester(t, "sudo -n iptables -A FORWARD -p tcp --dport 8080 -j DROP")
	if code, took := probe(t, l.client, l.serverIP); code == 0 || took < holdBack {
		t.Errorf("drop: exit %d after %v, want a timeout", code, took)
	}

	l.asTester(t, "sudo -n iptables -F FORWARD")
	l.asTester(t, "sudo -n iptables -A FORWARD -p tcp --dport 8080 -j REJECT --reject-with tcp-reset")
	if code, took := probe(t, l.client, l.serverIP); code == 0 || took >= holdBack {
		t.Errorf("reject: exit %d after %v, want an immediate refusal", code, took)
	}

	l.asTester(t, "sudo -n iptables -F FORWARD")
	if code, _ := probe(t, l.client, l.serverIP); code != 0 {
		t.Errorf("after the flush: exit %d, want the connection back", code)
	}
}

func TestRouterRestartKeepsForwardingAndDropsTheTesterRules(t *testing.T) {
	l := newRouterLab(t)
	l.asTester(t, "sudo -n iptables -A FORWARD -p tcp --dport 8080 -j DROP")
	if out := mustInBox(t, l.router, "iptables -S FORWARD"); !strings.Contains(out, "--dport 8080 -j DROP") {
		t.Fatalf("rule not in place: %s", out)
	}

	readyBefore := mustInBox(t, l.router, "stat -c %y /run/rq/ready")
	mustDocker(t, "restart", "-t", "1", l.router)
	waitReadyAgain(t, l.router, readyBefore)

	if got, _ := strconv.Atoi(strings.TrimSpace(mustInBox(t, l.router, "cat /proc/sys/net/ipv4/ip_forward"))); got != 1 {
		t.Errorf("ip_forward after restart: %d", got)
	}
	if out := mustInBox(t, l.router, "iptables -S FORWARD"); strings.Contains(out, "--dport 8080") {
		t.Errorf("the rule survived the restart: %s", out)
	}
}
