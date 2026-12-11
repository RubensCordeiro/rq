#!/usr/bin/env bash
set -u
cd "$(dirname "$0")/.." || exit 1

backends=${RQ_CHECK_IPTABLES_BACKENDS:-nft legacy}
committed=$(tr -d '[:space:]' < lab/router/backend)

if ! docker image inspect rq-box:local >/dev/null 2>&1; then
  echo "check-iptables: rq-box:local is missing; run make box-image" >&2
  exit 1
fi

id=rq-test-ipt-$(od -An -N4 -tx1 /dev/urandom | tr -d ' \n')
image=$id:local
containers=()
networks=()

cleanup() {
  local c n
  for c in ${containers[@]+"${containers[@]}"}; do docker rm -f "$c" >/dev/null 2>&1; done
  for n in ${networks[@]+"${networks[@]}"}; do docker network rm "$n" >/dev/null 2>&1; done
  containers=()
  networks=()
}
final() { cleanup; docker rmi -f "$image" >/dev/null 2>&1; }
trap final EXIT
trap 'exit 130' INT TERM

platform=$(docker image inspect rq-box:local --format '{{.Os}}/{{.Architecture}}')
info=$(docker info --format '{{.Name}}|{{.KernelVersion}}|{{.Architecture}}')
IFS='|' read -r engine kernel cpu <<< "$info"
echo "engine: $engine kernel $kernel $cpu"

if ! out=$(printf 'FROM rq-box:local\nRUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends iptables && rm -rf /var/lib/apt/lists/*\n' \
  | docker build -q --platform "$platform" -t "$image" - 2>&1); then
  echo "check-iptables: image build failed: $out" >&2
  exit 1
fi

rules_script='
ipt=$1
command -v "$ipt" >/dev/null 2>&1 || { echo "add rule: $ipt not found"; exit 1; }
out=$("$ipt" -A FORWARD -p tcp --dport 9 -j ACCEPT 2>&1) || { echo "add rule: $out"; exit 1; }
out=$("$ipt" -S FORWARD 2>&1) || { echo "list: $out"; exit 1; }
grep -q -- "--dport 9 -j ACCEPT" <<< "$out" || { echo "list: rule not shown: $out"; exit 1; }
out=$("$ipt" -D FORWARD -p tcp --dport 9 -j ACCEPT 2>&1) || { echo "delete rule: $out"; exit 1; }
out=$("$ipt" -S FORWARD 2>&1) || { echo "list again: $out"; exit 1; }
if grep -q -- "--dport 9 -j ACCEPT" <<< "$out"; then echo "list again: rule still shown"; exit 1; fi
'

probe_script='
s=$(date +%s%N)
out=$(nc -zv -w 3 "$1" 8080 2>&1)
rc=$?
echo "$rc $((($(date +%s%N) - s) / 1000000)) $out"
'

run() { docker run --rm --init --cap-add NET_ADMIN --name "$1" "$image" "${@:2}" 2>&1; }

fail() {
  fwd+=", $1"
  return 1
}

try() {
  local label=$1 out
  shift
  out=$("$@" 2>&1) || fail "$label: $out"
}

probe() {
  local out
  out=$(docker exec "$1" bash -c "$probe_script" _ "$2" 2>&1)
  [[ $out =~ ^[0-9]+\ [0-9]+ ]] || { echo "probe did not run: $out"; return 1; }
  echo "$out"
}

expect_connect() {
  local label=$1 client=$2 server_ip=$3 out i
  for i in 1 2 3 4 5; do
    out=$(probe "$client" "$server_ip") && [ "${out%% *}" = 0 ] && return 0
    sleep 0.5
  done
  fail "$label: no connection: $out"
}

expect_held_back() {
  local label=$1 out rc ms
  out=$(probe "$2" "$3") || { fail "$label fail: $out"; return 1; }
  read -r rc ms _ <<< "$out"
  if [ "$rc" = 0 ] || [ "$ms" -lt 2500 ]; then fail "$label fail: connection was not held back ($out)"; fi
}

expect_refused() {
  local label=$1 out rc ms
  out=$(probe "$2" "$3") || { fail "$label fail: $out"; return 1; }
  read -r rc ms _ <<< "$out"
  if [ "$rc" = 0 ] || [ "$ms" -ge 2500 ]; then fail "$label fail: connection was not refused at once ($out)"; fi
}

check_forwarding() {
  local ipt=$1 n1 n2 client server router rip1 rip2 s1 s2 server_ip
  n1=$id-n1-$ipt
  n2=$id-n2-$ipt
  client=$id-a-$ipt
  server=$id-b-$ipt
  router=$id-router-$ipt
  networks+=("$n1" "$n2")
  containers+=("$client" "$server" "$router")
  try "forward fail: networks" docker network create --internal "$n1" || return 1
  try "forward fail: networks" docker network create --internal "$n2" || return 1
  try "forward fail: start a" docker run -d --init --cap-add NET_ADMIN --name "$client" --network "$n1" "$image" sleep infinity || return 1
  try "forward fail: start b" docker run -d --init --cap-add NET_ADMIN --name "$server" --network "$n2" "$image" sleep infinity || return 1
  try "forward fail: start router" docker run -d --init --cap-add NET_ADMIN --sysctl net.ipv4.ip_forward=1 --name "$router" --network "$n1" "$image" sleep infinity || return 1
  try "forward fail: connect router" docker network connect "$n2" "$router" || return 1
  s1=$(docker network inspect "$n1" --format '{{(index .IPAM.Config 0).Subnet}}')
  s2=$(docker network inspect "$n2" --format '{{(index .IPAM.Config 0).Subnet}}')
  rip1=$(docker inspect "$router" --format "{{(index .NetworkSettings.Networks \"$n1\").IPAddress}}")
  rip2=$(docker inspect "$router" --format "{{(index .NetworkSettings.Networks \"$n2\").IPAddress}}")
  server_ip=$(docker inspect "$server" --format "{{(index .NetworkSettings.Networks \"$n2\").IPAddress}}")
  try "forward fail: route on a" docker exec "$client" ip route add "$s2" via "$rip1" || return 1
  try "forward fail: route on b" docker exec "$server" ip route add "$s1" via "$rip2" || return 1
  if [ -n "${RQ_CHECK_IPTABLES_FAIL_AFTER_START:-}" ]; then fail "forward fail: stopped on request"; return 1; fi
  docker exec -d "$server" python3 -m http.server 8080 --bind 0.0.0.0 >/dev/null 2>&1
  for _ in $(seq 50); do
    [ -n "$(docker exec "$server" ss -H -ltn 'sport = :8080' 2>/dev/null)" ] && break
    sleep 0.1
  done
  expect_connect "forward fail" "$client" "$server_ip" || return 1
  fwd+=', forward ok'

  try "drop fail: add rule" docker exec "$router" "iptables-$ipt" -A FORWARD -p tcp --dport 8080 -j DROP || return 1
  expect_held_back drop "$client" "$server_ip" || return 1
  fwd+=', drop ok'

  try "reject fail: flush" docker exec "$router" "iptables-$ipt" -F FORWARD || return 1
  try "reject fail: add rule" docker exec "$router" "iptables-$ipt" -A FORWARD -p tcp --dport 8080 -j REJECT --reject-with tcp-reset || return 1
  expect_refused reject "$client" "$server_ip" || return 1
  fwd+=', reject ok'

  try "flush fail" docker exec "$router" "iptables-$ipt" -F FORWARD || return 1
  expect_connect "flush fail" "$client" "$server_ip"
}

passed=""
for backend in $backends; do
  name=$id-rules-$backend
  containers+=("$name")
  if out=$(run "$name" bash -c "$rules_script" _ "iptables-$backend"); then
    fwd=""
    check_forwarding "$backend" && passed="$passed $backend "
    echo "$backend: rules ok$fwd"
    cleanup
  else
    echo "$backend: rules fail: $(tr '\n' ' ' <<< "${out}" | sed 's/ *$//')"
  fi
done

if [[ "$passed" == *" $committed "* ]]; then
  echo "committed backend $committed: ok"
  exit 0
fi
echo "committed backend $committed: fail"
case "$passed" in
  "") echo "neither backend passes every step on this engine" ;;
  *) echo "backends that pass here:$passed" ;;
esac
exit 1
