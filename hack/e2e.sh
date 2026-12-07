#!/bin/sh
# End-to-end check against a running panel and its cluster: creates a throwaway
# organization and a Paper server with plugins, then exercises the paths that
# only a real server can prove, and cleans up after itself.
#
#   AVSYS_URL=http://localhost:8080 AVSYS_TOKEN=avsys_... ./hack/e2e.sh
#
# The token must belong to an instance admin (it creates an organization).
# Optional: AVSYS_SSH_PORT (2222), AVSYS_ROUTER_HOST (127.0.0.1), AVSYS_ROUTER_PORT (25565).
# AVSYS_E2E_KEEP_ON_FAILURE=1 leaves the organization and server in place when a check fails.
# AVSYS_E2E_CONTAINER_LOG is a command that prints the whole log of a server's
# running game container, given the organization and the server as $1 and
# $2: what the image prints before the game starts is only there.
# AVSYS_E2E_EXITED_LOG is a command that prints the log of a server's game as
# it last exited, given the organization and the server as $1 and $2. The
# panel's console shows the game that is running, which after an exit is the
# next one; why the last one stopped is only in its own log.
# AVSYS_E2E_PYTHON_ON_NODE (python3) is a python3 that runs a script it is
# given on its input from where AVSYS_E2E_NODE_IP can be reached, which
# reaches servers' extra ports as players' programs do.
# AVSYS_E2E_PART runs one part of it: content, lifecycle, history or servers. Each
# makes its own server, so that the parts can run side by side, each on a
# cluster of its own, as CI runs them. Unset, all of them run, one after
# another, on one server.
# AVSYS_E2E_DOWN_NODE names a node that AVSYS_E2E_NODE_DOWN takes down and
# AVSYS_E2E_NODE_UP brings back, commands run with sh -c, for moving a server
# off a node that is down; AVSYS_E2E_ON_DOWN_NODE runs a command on that node.
# The panel must not be on it. Unset, that is skipped.
# AVSYS_E2E_PANEL_EXEC is a command that runs a program in the panel's
# container, given it and its arguments, with its input; and
# AVSYS_E2E_PANEL_RESTART restarts the panel and waits for it, run with sh
# -c: a world kept the way the library kept them before is made with the
# panel's restic, and the panel restarted to keep it as its own files.
# Unset, that is skipped.
# AVSYS_E2E_LIST_BUDGET_MS (200) is how long the panel may take over a read
# of a list, such as the servers or the templates, before the run fails. The
# few that read the repository's snapshots have budgets of their own; see
# timings.
set -eu

: "${AVSYS_URL:?set AVSYS_URL to the panel address}"
: "${AVSYS_TOKEN:?set AVSYS_TOKEN to an instance admin API token}"
SSH_PORT=${AVSYS_SSH_PORT:-2222}
ROUTER_HOST=${AVSYS_ROUTER_HOST:-127.0.0.1}
ROUTER_PORT=${AVSYS_ROUTER_PORT:-25565}
HERE=$(cd "$(dirname "$0")" && pwd)

API=$AVSYS_URL/api/v1
ORG=e2e-$(date +%s)
SRV=$API/orgs/$ORG/servers/probe
HOST=probe.$ORG.test
WORK=$(mktemp -d)

# Each answer of the API says how long the panel took over it, in its
# Server-Timing header. call notes that, with what was asked, in $TIMES;
# the run ends by saying which were slowest, and fails if a list was slow.
TIMES=$WORK/times
call() {
  _heads=$(mktemp "$WORK/heads.XXXXXX" 2>/dev/null) || _heads=/dev/null
  _called=0
  curl -sS -D "$_heads" -H "Authorization: Bearer $AVSYS_TOKEN" "$@" || _called=$?
  timed "$_heads" "$@" || true
  [ "$_heads" = /dev/null ] || rm -f "$_heads"
  return $_called
}
# timed HEADERS CURL_ARGS...: notes the method, the address and the time the
# panel gave, if it gave one.
timed() {
  _took=$(tr -d '\r' < "$1" | sed -n 's/^[Ss][Ee][Rr][Vv][Ee][Rr]-[Tt][Ii][Mm][Ii][Nn][Gg]:.*app;dur=\([0-9.]*\).*/\1/p' | tail -n 1)
  shift
  [ -n "$_took" ] || return 0
  _method=GET
  _url=
  while [ $# -gt 0 ]; do
    case "$1" in
      -X) _method=$2; shift ;;
      -d|--data|--data-binary|-F) [ "$_method" = GET ] && _method=POST; shift ;;
      -T) [ "$_method" = GET ] && _method=PUT; shift ;;
      http://*|https://*) _url=$1 ;;
    esac
    shift
  done
  printf '%s\t%s\t%s\n' "$_method" "${_url#"$API"}" "$_took" >> "$TIMES"
}
# A read of a list is answered within this. Anything over it is far off the
# few milliseconds most take; it is set loose enough that a slow runner does
# not fail the run for nothing.
LIST_BUDGET_MS=${AVSYS_E2E_LIST_BUDGET_MS:-200}
# timings: the slowest routes of the run, and every read of a list that took
# longer than the budget, failing if there was one.
timings() {
  [ -s "$TIMES" ] || { echo "no request said how long it took"; return 1; }
  python3 - "$TIMES" "$LIST_BUDGET_MS" <<'PY'
import re, statistics, sys

# A name or ID after one of these is the one asked about, not the route.
PLACEHOLDER = {"orgs": "{org}", "servers": "{server}", "templates": "{template}",
               "worlds": "{world}", "snapshots": "{id}", "members": "{user}",
               "invites": "{token}", "ssh-keys": "{id}", "tokens": "{id}",
               "minecraft-accounts": "{uuid}", "nodes": "{node}", "users": "{user}",
               "player-lists": "{list}", "players": "{uuid}"}
# Reads of lists, and of one thing in them, that a page waits on. Not
# streams, downloads, uploads, the files and logs of a server (read from its
# volume), nor what is fetched from elsewhere (Modrinth, an offsite copy).
LISTS = re.compile(r"^(/orgs(/\{org\}(/(servers(/\{server\}(/snapshots)?)?|members|invites|"
                   r"templates(/\{template\})?|worlds(/\{world\})?|player-lists(/\{list\})?|snapshots(/\{id\})?|"
                   r"backup-policy|domains))?)?|/me(/(ssh-keys|tokens|minecraft-accounts))?|/nodes)$")

def route(url):
    path, _, query = url.partition("?")
    parts = path.split("/")
    for i in range(1, len(parts)):
        if parts[i - 1] in PLACEHOLDER and parts[i]:
            parts[i] = PLACEHOLDER[parts[i - 1]]
    return "/".join(parts), query

budget = float(sys.argv[2])
# Reads that list the repository's snapshots run restic the first time after
# the repository changed; those of one snapshot, or of a template, read its
# record out of it the first time it is asked for. On a runner that takes up
# to half a second, and the organization's list, which also measures the
# repository, a second: they have budgets of their own, twice that.
OWN = {"/orgs/{org}/snapshots": 2000, "/orgs/{org}/servers/{server}/snapshots": 1000,
       "/orgs/{org}/snapshots/{id}": 1000, "/orgs/{org}/templates/{template}": 1000}
by_route, over, lists, slowest, list_routes = {}, [], 0, (0.0, ""), {}
for line in open(sys.argv[1]):
    try:
        method, url, took = line.rstrip("\n").split("\t")
        took = float(took)
    except ValueError:
        continue
    path, query = route(url)
    # A request told to wait for something is as slow as that is.
    waits = "wait=true" in query
    by_route.setdefault(f"{method} {path}" + (" (waiting)" if waits else ""), []).append(took)
    if method == "GET" and LISTS.match(path) and not waits:
        lists += 1
        slowest = max(slowest, (took, f"{method} {path}"))
        list_routes.setdefault(path, []).append(took)
        if took > OWN.get(path, budget):
            over.append((took, f"{method} {url}", OWN.get(path, budget)))

print("slowest routes (requests, median, slowest):")
for name, times in sorted(by_route.items(), key=lambda kv: -max(kv[1]))[:12]:
    print(f"  {name:<68} {len(times):>4} {statistics.median(times):>9.1f} ms {max(times):>9.1f} ms")
print("reads of lists (requests, slowest, budget):")
for path, times in sorted(list_routes.items(), key=lambda kv: -max(kv[1])):
    print(f"  GET {path:<64} {len(times):>4} {max(times):>9.1f} ms {OWN.get(path, budget):>6.0f} ms")
sys.stdout.flush()
for took, what, allowed in sorted(over, reverse=True):
    print(f"FAIL: {what} took {took:.0f} ms, over the {allowed:.0f} ms it may take", file=sys.stderr)
if over:
    sys.exit(1)
print(f"ok: every read of a list answered within its budget, {budget:.0f} ms but for {len(OWN)} routes ({lists} of them; slowest {slowest[1]}, {slowest[0]:.1f} ms)")
PY
}
field() { python3 -c "import json,sys; d=json.load(sys.stdin); print(eval(sys.argv[1], {'d': d}))" "$1"; }
step() { printf '\n== %s\n' "$1"; }
fail() { printf 'FAIL: %s\n' "$1" >&2; exit 1; }
expect() { case "$2" in *"$3"*) printf 'ok: %s\n' "$1" ;; *) fail "$1: expected to find '$3' in: $2" ;; esac; }
PART=${AVSYS_E2E_PART:-all}
case "$PART" in all|content|lifecycle|history|servers) ;; *) fail "AVSYS_E2E_PART is content, lifecycle, history or servers, not $PART" ;; esac
part() { [ "$PART" = all ] || [ "$PART" = "$1" ]; }
# A datapack from a URL, and a resource pack made here: put on the probe
# and, later, on a server made with files from this computer.
PACK=https://cdn.modrinth.com/data/OhduvhIc/versions/8cEJouzY/Veinminer-1.2.4.zip
make_packs() {
  python3 - "$WORK/pack.zip" "$WORK/nested.zip" "$WORK/pack2.zip" <<'PY'
import sys, zipfile
with zipfile.ZipFile(sys.argv[1], "w") as z:
    z.writestr("pack.mcmeta", '{"pack":{"pack_format":46,"description":"e2e"}}')
    z.writestr("assets/minecraft/lang/en_us.json", '{"menu.singleplayer":"e2e"}')
with zipfile.ZipFile(sys.argv[2], "w") as z:
    z.writestr("E2E Pack/pack.mcmeta", '{"pack":{"pack_format":46,"description":"e2e"}}')
# A second, to join with the first.
with zipfile.ZipFile(sys.argv[3], "w") as z:
    z.writestr("pack.mcmeta", '{"pack":{"pack_format":46,"description":"e2e two"}}')
    z.writestr("assets/minecraft/lang/en_us.json", '{"menu.singleplayer":"two","menu.multiplayer":"two"}')
PY
  PACK_SHA=$(python3 -c 'import hashlib,sys; print(hashlib.sha1(open(sys.argv[1],"rb").read()).hexdigest())' "$WORK/pack.zip")
  PACK2_SHA=$(python3 -c 'import hashlib,sys; print(hashlib.sha1(open(sys.argv[1],"rb").read()).hexdigest())' "$WORK/pack2.zip")
}
# set_spec BODY [SERVER]: changes a server's settings, failing with the panel's
# answer if it refused. Its answer is not otherwise needed, and a change
# that was refused would show only later, as something else.
set_spec() {
  out=$(call -X PATCH -d "$1" "${2:-$SRV}")
  case "$out" in *'"spec"'*) ;; *) fail "a change of settings was refused: $out" ;; esac
}

cleanup() {
  status=$?
  # A node cordoned for a check that failed takes servers again.
  [ -n "${CORDONED:-}" ] && sh -c "$AVSYS_E2E_ON_NODE kubectl uncordon $CORDONED" >/dev/null 2>&1 || true
  if [ $status -ne 0 ] && [ -n "${AVSYS_E2E_KEEP_ON_FAILURE:-}" ]; then
    # Whoever started this wants to look at what is left, and will remove it.
    # The key goes regardless: its private half is deleted with $WORK, so it
    # would only be clutter on the administrator's account.
    [ -n "${KEY_ID:-}" ] && call -X DELETE "$API/me/ssh-keys/$KEY_ID" >/dev/null 2>&1 || true
    rm -rf "$WORK"
    echo "FAILED (exit $status); $ORG left in place"
    return
  fi
  step "cleaning up"
  for name in $(call "$API/orgs/$ORG/servers" | field "' '.join(s['name'] for s in d)" 2>/dev/null); do
    call -X DELETE "$API/orgs/$ORG/servers/$name?snapshot=false" >/dev/null 2>&1 || true
  done
  # The organization can only go once its servers are gone.
  for _ in $(seq 1 30); do
    [ "$(call "$API/orgs/$ORG/servers" | field 'len(d)' 2>/dev/null)" = 0 ] && break
    sleep 2
  done
  call -X DELETE "$API/orgs/$ORG?snapshots=delete" >/dev/null 2>&1 || true
  [ -n "${KEY_ID:-}" ] && call -X DELETE "$API/me/ssh-keys/$KEY_ID" >/dev/null 2>&1 || true
  rm -rf "$WORK"
  [ "${REFETCHED:-0}" -gt 0 ] && echo "note: $REFETCHED time(s) the game could not fetch what it runs and was started again"
  [ $status -eq 0 ] && echo "PASS" || echo "FAILED (exit $status)"
}
trap cleanup EXIT

# The last lines of the game's log, for explaining a failure. The stream sends
# a reset each time it reattaches, followed by the log so far.
game_log() {
  call -N --max-time 5 "${1:-$SRV}/console" 2>/dev/null | python3 -c '
import json, sys
lines = []
for raw in sys.stdin:
    if not raw.startswith("data: "):
        continue
    try:
        data = json.loads(raw[6:])
    except ValueError:
        continue
    if data is None:
        lines = []
    elif isinstance(data, list):
        lines += [str(line) for line in data]
print("\n".join("  | " + line for line in lines[-40:]))' || true
}

# wait_phase PHASE [SERVER]: the probe unless another server is named.
# What the game image prints when it could not fetch what it runs: the jar's
# own site did not answer, or its name did not resolve. That is somebody
# else's service or the network between, not what is being tested here, and
# the cluster starts the game again by itself. Only the image's own line
# about a download counts: a timeout mentioned anywhere else in the log, by
# the game or a plugin, says nothing about why the game stopped.
FETCH_FAILED='\[init\].*\[ERROR\].*[Dd]ownload|Failed to download mojang_[^ ]*\.jar|IOException: Request to https://[a-z.-]*mojang\.com/[^ ]* (using DIRECT )?failed'
# Paper's own launcher says it its own way, as it fetches the game's jar from
# Mojang, and so does Fabric's.
# How many times that happened in this run, said at the end so that it shows.
REFETCHED=0

# exited_log SERVER_URL: the log of the game that last exited there, if this
# run was told how to get at it, and nothing if not.
exited_log() {
  [ -n "${AVSYS_E2E_EXITED_LOG:-}" ] || return 0
  org=$(printf '%s' "$1" | sed -E 's|.*/orgs/([^/]+)/servers/.*|\1|')
  server=$(printf '%s' "$1" | sed -E 's|.*/servers/([^/]+).*|\1|')
  sh -c "$AVSYS_E2E_EXITED_LOG" exited-log "$org" "$server" 2>/dev/null | sed 's/^/  | /' || true
}

wait_phase() {
  target=${2:-$SRV}
  excused=0
  # One limit for all of it, six minutes of looks three seconds apart, which
  # the wait for a restart below is taken out of.
  looks=120
  while [ "$looks" -gt 0 ]; do
    looks=$((looks - 1))
    phase=$(call "$target" | field "d['status'].get('phase')")
    [ "$phase" = "$1" ] && return 0
    # The panel itself waits out a name it could not look up, as starting.
    # That is said here, so that it shows in the run.
    if [ "$phase" = Starting ]; then
      message=$(call "$target" | field "d['status'].get('message') or ''")
      case "$message" in *"could not look up"*)
        if [ "$message" != "${noted:-}" ]; then
          noted=$message
          REFETCHED=$((REFETCHED + 1))
          printf 'note: %s\n' "$message"
        fi ;;
      esac
    fi
    if [ "$phase" = Error ]; then
      message=$(call "$target" | field "d['status'].get('message')")
      # Why it stopped is in the log of the game that exited. The console
      # may by now be showing the one started after it.
      log=$(exited_log "$target")
      [ -n "$log" ] || log=$(game_log "$target")
      # A failed fetch is waited out, twice at most. Anything else that
      # stops the game fails the run at once.
      if [ "$excused" -lt 2 ] && printf '%s' "$log" | grep -Eq "$FETCH_FAILED"; then
        excused=$((excused + 1))
        REFETCHED=$((REFETCHED + 1))
        printf 'note: the game could not fetch what it runs, and is being started again:\n%s\n' "$(printf '%s' "$log" | grep -E "$FETCH_FAILED|Caused by" | tail -3)"
        # Until the game has been started again, so that the same exit is not counted twice.
        while [ "$looks" -gt 0 ] && [ "$(call "$target" | field "d['status'].get('phase')")" = Error ]; do
          looks=$((looks - 1))
          sleep 3
        done
        continue
      fi
      printf 'server went to Error: %s\nThe end of its log:\n' "$message" >&2
      printf '%s\n' "$log" >&2
      fail "server went to Error: $message"
    fi
    sleep 3
  done
  printf 'The end of its log:\n' >&2
  game_log "$target" >&2
  fail "timed out waiting for $1 (last phase: $phase)"
}

# game_clean WHAT [SERVER]: the game's own log of its last run says nothing
# went wrong: no error, no exception, no setting it could not read, no
# command that failed. What the panel writes for the game, and how it stops
# it, shows up there and nowhere else. A run that stopped is still in it.
game_clean() {
  log=$(call -f "${2:-$SRV}/files/content?path=/logs/latest.log") || fail "$1: the game's log could not be read"
  [ -n "$log" ] || fail "$1: the game's log is empty"
  logged_clean "$1" "$log"
  echo "ok: $1"
}

# logged_clean WHAT LOG: fails if a log has something gone wrong in it.
# Mojang's own services not answering in time is theirs and the runner's
# network, not ours: the game fetching its sign-in keys is let pass when it
# only timed out or could not find the host, and fails like anything else
# otherwise.
logged_clean() {
  bad=$(printf '%s\n' "$2" \
    | grep -vE 'Yggdrasil Key Fetcher/ERROR\]: Failed to request yggdrasil public key|authlib\.exceptions\.MinecraftClientException: Failed to read from https://[a-z.]*(minecraftservices|mojang)\.com/.* due to (Connect timed out|Read timed out|.*UnknownHost)|^Caused by: java\.net\.(SocketTimeoutException|UnknownHostException|ConnectException)' \
    | grep -E '[ /](ERROR|FATAL)\]|Exception|Failed to parse|An unexpected error occurred' | head -10)
  [ -z "$bad" ] || fail "$1: the game logged:
$bad"
}

# earlier_clean WHAT [SERVER]: the run before the current one, which the game
# packed away as it started again, is clean too.
earlier_clean() {
  name=$(call -f "${2:-$SRV}/logs" | field "[l['name'] for l in d['logs'] if l['kind'] == 'log'][0]") || fail "$1: no earlier run is listed"
  log=$(call -f "${2:-$SRV}/logs/file?name=$name" | field "'\\n'.join(l['text'] for l in d['lines'])") || fail "$1: $name could not be read"
  logged_clean "$1" "$log"
  echo "ok: $1"
}

# stopped_clean WHAT [SERVER]: the game's last run ended as a game that was
# told to stop does, saying so, rather than being cut off.
stopped_clean() {
  game_clean "$1" "${2:-}"
  case "$(call -f "${2:-$SRV}/files/content?path=/logs/latest.log")" in
    *"Stopping server"*) ;;
    *) fail "$1: the game's log does not end with it stopping" ;;
  esac
}

# act ACTION [SERVER]: asks a server to start, stop or restart, failing if
# that is refused.
act() {
  out=$(call -X POST "${2:-$SRV}/$1")
  case "$out" in *'"spec"'*) ;; *) fail "asking it to $1 was refused: $out" ;; esac
}

# phase_now [SERVER]: what the server is doing, as the panel says.
phase_now() { call "${1:-$SRV}" | field "d['status'].get('phase')"; }

# settled [SERVER]: waits until the status is of the server's settings as
# they are now. Straight after a change it may still say what the server was
# doing before, which is not what the change did.
settled() {
  for _ in $(seq 1 60); do
    [ "$(call "${1:-$SRV}" | field "d['status'].get('observedGeneration', 0) >= d['generation']")" = True ] && return 0
    sleep 1
  done
  fail "the status never caught up with the settings"
}

# wait_until PHASE [SERVER]: as wait_phase, for a phase the server passes
# through on the way, which it is caught in or has gone by.
wait_until() {
  for _ in $(seq 1 120); do
    [ "$(phase_now "${2:-$SRV}")" = "$1" ] && return 0
    sleep 1
  done
  fail "it was never $1 (it is $(phase_now "${2:-$SRV}"))"
}

# stays PHASE SECONDS [SERVER]: nothing changes it from PHASE for a while.
stays() {
  for _ in $(seq 1 "$2"); do
    now=$(phase_now "${3:-$SRV}")
    [ "$now" = "$1" ] || fail "it did not stay $1: it went $now"
    sleep 1
  done
}

# public_port NAME: the public port the probe's extra port of that name was
# given, once it has one.
public_port() {
  for _ in $(seq 1 60); do
    n=$(call "$SRV" | field "next((p.get('publicPort', 0) for p in d['status'].get('ports', []) if p['name'] == '$1'), 0)")
    [ "$n" != 0 ] && echo "$n" && return 0
    sleep 2
  done
  fail "its port $1 was not opened: $(call "$SRV" | field "d['status'].get('ports')")"
}

# probe_port WHAT PORT: reaches a public port of the node once, as a player's
# program does (see portping.py). It is run by AVSYS_E2E_PYTHON_ON_NODE, a
# python3 that reads the script from its input, from where the node's
# address can be reached: the machine running this may not reach it.
probe_port() {
  ${AVSYS_E2E_PYTHON_ON_NODE:-python3} - "$1" "$AVSYS_E2E_NODE_IP" "$2" < "$HERE/portping.py"
}

# portping WHAT PORT: probe_port, retrying while the port is not yet
# answered.
portping() {
  for _ in $(seq 1 20); do
    out=$(probe_port "$1" "$2" 2>&1) && [ "$out" != unreachable ] && echo "$out" && return 0
    sleep 2
  done
  echo "$out"
}

step "organization and server"
call -d "{\"name\":\"E2E $ORG\",\"slug\":\"$ORG\"}" "$API/orgs" >/dev/null
POLICY=$API/orgs/$ORG/backup-policy
expect "daily snapshots are on unless switched off" "$(call "$POLICY" | field "(d['enabled'], d['keep']['daily'], 'next' in d)")" "(True, 7, True)"
expect "a policy that keeps nothing is refused" "$(call -o /dev/null -w '%{http_code}' -X PUT -d '{"enabled":true,"minute":540,"keep":{"daily":0}}' "$POLICY")" 400
# Off for this run, so that nothing happens by the clock in the middle of it.
# The schedule is run by hand further down.
expect "they can be switched off" "$(call -X PUT -d '{"enabled":false,"minute":540,"keep":{"daily":7,"weekly":4,"monthly":12,"yearly":2}}' "$POLICY" | field "(d['enabled'], 'next' in d)")" "(False, False)"
# WorldEdit is here on purpose: its newest builds need a newer Java than this
# game version ships with, so it proves a version that actually loads is chosen.
created=$(call -d "{\"name\":\"probe\",\"spec\":{\"eula\":true,\"loader\":\"paper\",\"version\":\"1.21.4\",
  \"resources\":{\"memory\":\"2Gi\"},\"storage\":{\"size\":\"2Gi\"},\"expose\":{\"hostname\":\"$HOST\"},
  \"properties\":{\"motd\":\"e2e probe\"},
  \"mods\":[{\"source\":\"modrinth\",\"kind\":\"plugin\",\"project\":\"luckperms\"},{\"source\":\"modrinth\",\"kind\":\"plugin\",\"project\":\"worldedit\"}]}}" "$API/orgs/$ORG/servers")
case "$created" in *'"spec"'*) ;; *) fail "the server was not created: $created" ;; esac
expect "content is pinned when added" "$(echo "$created" | field "all(m.get('version') for m in d['spec']['mods'])")" True
expect "content fits the game's Java" "$(echo "$created" | field "d['java']['effective'] == d['java']['game'] == 21")" True
expect "a new server has Aikar's flags" "$(echo "$created" | field "d['spec']['jvm']")" "{'aikarFlags': True}"
wait_phase Running
echo "ok: server reached Running"
game_clean "and its log is clean"
if [ -n "${AVSYS_E2E_CONTAINER_LOG:-}" ]; then
  expect "and the game was started with them" "$(sh -c "$AVSYS_E2E_CONTAINER_LOG" container-log "$ORG" probe 2>/dev/null)" "Using Aikar's flags"
else
  echo "skipped: the game's own container log is not available to this run"
fi

# What a server is given, and shows: its console, files, content.
if part content; then

step "console"
plugins=$(call -d '{"command":"plugins"}' "$SRV/console" | field "d['output']")
expect "LuckPerms is loaded" "$plugins" LuckPerms
expect "WorldEdit is loaded" "$plugins" WorldEdit
expect "log is streamed" "$(call -N --max-time 4 "$SRV/console" 2>/dev/null || true)" "Done ("
# Typed at the server console, a message is from the server. Over RCON the
# game would call its sender Rcon.
expect "a command typed at the server console answers with nothing, its output being in the log" "$(call -d '{"command":"say hello from the panel","as":"server"}' "$SRV/console" | field "d['output'] == ''")" True
sleep 2
expect "and is then from the server" "$(call -N --max-time 4 "$SRV/console" 2>/dev/null || true)" "[Server] hello from the panel"
expect "one command at a time" "$(call -o /dev/null -w '%{http_code}' -d '{"command":"say a\nsay b","as":"server"}' "$SRV/console")" 400
# The game's own commands, to complete them at the console: the panel has
# the game write them out for the probe's version, once, in a pod of its
# own, and keeps them; and adds the plugins' from the server's help.
commands_code=202
for _ in $(seq 1 90); do
  commands_code=$(call -o "$WORK/commands.json" -w '%{http_code}' "$SRV/console/commands")
  [ "$commands_code" = 202 ] || break
  sleep 2
done
expect "the game's commands are made for its version" "$commands_code" 200
expect "and are its command tree" "$(python3 -c 'import json, sys; d = json.load(open(sys.argv[1])); print(d["type"], sorted(k for k in ("execute", "gamemode", "time") if k in d["children"]))' "$WORK/commands.json")" "root ['execute', 'gamemode', 'time']"
expect "and are kept" "$(call -o /dev/null -w '%{http_code}' "$SRV/console/commands")" 200
# With the plugins' commands, read from the running server's help
# (minecraft:help, as Paper's help is Bukkit's): names, and arguments with
# no kind; the game's own namespaced names are left out.
expect "with its plugins' commands, from its help" "$(python3 -c 'import json, sys; d = json.load(open(sys.argv[1]))["children"]; print(sorted(k for k in ("luckperms", "lp", "minecraft:give") if k in d), d["lp"]["children"]["args"])' "$WORK/commands.json")" "['lp', 'luckperms'] {'type': 'argument', 'executable': True}"

step "members picked for the whitelist"
# The player this user says they are: the one linked already, or one linked
# for the run and taken off after.
ME=$(call "$API/me" | field "d['user']['id']")
PLAYER=$(call "$API/me" | field "(d.get('minecraft') or {}).get('name', '')")
linked_here=""
if [ -z "$PLAYER" ]; then
  # Looked up with Mojang, which turns requests down now and then.
  for _ in $(seq 1 6); do
    PLAYER=$(call -X PUT -d '{"name":"Notch"}' "$API/me/minecraft" | field "d['name']" 2>/dev/null) && break
    sleep 10
  done
  [ -n "$PLAYER" ] || fail "a player could not be linked"
  linked_here=1
fi
whitelisted() { call -d '{"command":"whitelist list"}' "$SRV/console" | field "d['output']"; }
# Its whitelist on in game: with it off there, the panel takes nobody off it.
call -d '{"command":"whitelist on"}' "$SRV/console" >/dev/null
set_spec '{"spec":{"autoWhitelist":"off","whitelistMembers":{"also":["'"$ME"'"]}}}'
for _ in $(seq 1 20); do whitelisted | grep -q "$PLAYER" && break; sleep 1; done
expect "a member picked is put on the whitelist, though no role is" "$(whitelisted)" "$PLAYER"
set_spec '{"spec":{"autoWhitelist":"viewer","whitelistMembers":{"also":[],"except":["'"$ME"'"]}}}'
for _ in $(seq 1 20); do whitelisted | grep -q "$PLAYER" || break; sleep 1; done
case "$(whitelisted)" in *"$PLAYER"*) fail "a member left out stays off the whitelist, though every member is on it" ;; *) echo "ok: a member left out stays off the whitelist, though every member is on it" ;; esac
# Every account a member plays as is on it, their alts too, and an alt
# unlinked is taken off.
set_spec '{"spec":{"autoWhitelist":"viewer","whitelistMembers":null}}'
ALT=""
for _ in $(seq 1 6); do
  ALT=$(call -d '{"name":"jeb_"}' "$API/me/minecraft-accounts" | field "[a['uuid'] for a in d if a['name'].lower() == 'jeb_'][0]" 2>/dev/null) && break
  sleep 10
done
[ -n "$ALT" ] || fail "an alt could not be linked"
for _ in $(seq 1 20); do whitelisted | grep -qi "jeb_" && break; sleep 1; done
expect "a member's alt is on the whitelist with them" "$(whitelisted)" "jeb_"
expect "and so is their main one" "$(whitelisted)" "$PLAYER"
call -X DELETE "$API/me/minecraft-accounts/$ALT" >/dev/null
for _ in $(seq 1 20); do whitelisted | grep -qi "jeb_" || break; sleep 1; done
case "$(whitelisted)" in *jeb_*) fail "an alt unlinked stays on the whitelist" ;; *) echo "ok: an alt unlinked is taken off" ;; esac
# Anyone at the console can change the whitelist too. A member taken off
# there is put back at the next look at the lists; a player added there is
# left on, and shown in Settings, from where they can be taken off.
call -d '{"command":"whitelist add Grumm"}' "$SRV/console" >/dev/null
expect "a member is taken off at the console" "$(call -d '{"command":"whitelist remove '"$PLAYER"'"}' "$SRV/console" | field "d['output']")" "Removed"
# A change to who is picked is such a look, at once.
set_spec '{"spec":{"whitelistMembers":{"also":["'"$ME"'"]}}}'
for _ in $(seq 1 20); do whitelisted | grep -q "$PLAYER" && break; sleep 1; done
expect "a member taken off at the console is put back" "$(whitelisted)" "$PLAYER"
expect "a player added at the console is left on" "$(whitelisted)" "Grumm"
expect "and shown in Settings as added in game" "$(call "$SRV/lists" | field "[p['name'] for p in d['whitelist']['inGame']]")" "Grumm"
expect "and taken off from there" "$(call -X DELETE -o /dev/null -w '%{http_code}' "$SRV/lists/whitelist/Grumm")" 204
case "$(whitelisted)" in *Grumm*) fail "a player taken off from Settings stays on the whitelist" ;; *) echo "ok: and is then off the whitelist" ;; esac
expect "and the member is still on" "$(whitelisted)" "$PLAYER"
set_spec '{"spec":{"autoWhitelist":"off","whitelistMembers":null}}'
# One typed in its settings is put on at once, and taken off when it is
# taken out: the image only ever adds to the list.
set_spec '{"spec":{"whitelist":["Dinnerbone"]}}'
for _ in $(seq 1 20); do whitelisted | grep -qi "Dinnerbone" && break; sleep 1; done
expect "a player typed in the settings is put on the whitelist" "$(whitelisted)" "Dinnerbone"
set_spec '{"spec":{"whitelist":null}}'
for _ in $(seq 1 20); do whitelisted | grep -qi "Dinnerbone" || break; sleep 1; done
case "$(whitelisted)" in *Dinnerbone*) fail "a player taken out of the settings stays on the whitelist" ;; *) echo "ok: and taken off when taken out" ;; esac
if [ -n "$linked_here" ]; then call -X DELETE "$API/me/minecraft" >/dev/null; fi

step "saved lists of players"
# Two saved lists, one of them used for the whitelist from the start: their
# players are on it, and it follows each list as it is changed.
LISTS=$API/orgs/$ORG/player-lists
CLUB=""
EVENT=""
for _ in $(seq 1 6); do
  # Looked up with Mojang, which turns requests down now and then: then
  # no list is made, and it is asked again.
  CLUB=$(call -d '{"name":"Club","names":["Dinnerbone","jeb_"]}' "$LISTS" | field "d['id']" 2>/dev/null) && break
  sleep 10
done
[ -n "$CLUB" ] || fail "a list of players could not be made"
for _ in $(seq 1 6); do
  EVENT=$(call -d '{"name":"Event","names":["Grumm"]}' "$LISTS" | field "d['id']" 2>/dev/null) && break
  sleep 10
done
[ -n "$EVENT" ] || fail "a second list of players could not be made"
set_spec '{"spec":{"whitelistLists":["'"$CLUB"'","'"$EVENT"'"]}}'
for _ in $(seq 1 20); do whitelisted | grep -qi "Grumm" && whitelisted | grep -qi "Dinnerbone" && break; sleep 1; done
expect "a saved list's players are put on the whitelist" "$(whitelisted)" "Dinnerbone"
expect "and the other list's too" "$(whitelisted)" "Grumm"
expect "both lists say the server uses them" "$(call "$LISTS" | field "sorted(len(l['servers']) for l in d)")" "[1, 1]"
case "$(call "$SRV/lists" | field "[p['name'] for p in d['whitelist']['inGame']]")" in *jeb_*|*Grumm*) fail "a list's players are shown as added in game" ;; *) echo "ok: and are not shown as added in game" ;; esac
# A change to the list reaches the server.
call -d '{"names":["Notch"]}' "$LISTS/$CLUB/players" >/dev/null
for _ in $(seq 1 20); do whitelisted | grep -qi "Notch" && break; sleep 1; done
expect "a player added to a list is put on the whitelist" "$(whitelisted)" "Notch"
DINNERBONE=$(call "$LISTS/$CLUB" | field "[p['uuid'] for p in d['players'] if p['name'] == 'Dinnerbone'][0]")
call -X DELETE "$LISTS/$CLUB/players/$DINNERBONE" >/dev/null
for _ in $(seq 1 20); do whitelisted | grep -qi "Dinnerbone" || break; sleep 1; done
case "$(whitelisted)" in *Dinnerbone*) fail "a player taken off a list stays on the whitelist" ;; *) echo "ok: a player taken off a list is taken off the whitelist" ;; esac
# A list deleted is dropped from the server, and its players taken off.
expect "a list is deleted" "$(call -X DELETE -o /dev/null -w '%{http_code}' "$LISTS/$CLUB")" 204
for _ in $(seq 1 20); do whitelisted | grep -qi "jeb_" || break; sleep 1; done
case "$(whitelisted)" in *jeb_*|*Notch*) fail "a deleted list's players stay on the whitelist" ;; *) echo "ok: a deleted list's players are taken off" ;; esac
expect "and the other list's stay on" "$(whitelisted)" "Grumm"
expect "the server no longer names it" "$(call "$SRV" | field "d['spec'].get('whitelistLists')")" "['$EVENT']"
# A Bedrock player, looked up by gamertag with GeyserMC: the game cannot
# look up his name, so he goes on by whitelist.json, with the UUID Floodgate
# gives him, and the game reads it again. The probe has no Floodgate: his
# name has Floodgate's prefix as it comes.
TIM=""
for _ in $(seq 1 6); do
  TIM=$(call -d '{"bedrock":["Tim203"]}' "$LISTS/$EVENT/players" | field "[p['uuid'] for p in d['players'] if p['kind'] == 'bedrock'][0]" 2>/dev/null) && break
  sleep 10
done
[ -n "$TIM" ] || fail "a Bedrock player could not be put on a list"
expect "a Bedrock player is kept by the UUID Floodgate gives him" "$TIM" "0000000000000000000901f64f65c7c3"
for _ in $(seq 1 20); do whitelisted | grep -q "\.Tim203" && break; sleep 1; done
expect "a Bedrock player on a list is put on the whitelist" "$(whitelisted)" ".Tim203"
expect "by his UUID" "$(call "$SRV/files/content?path=/whitelist.json")" "00000000-0000-0000-0009-01f64f65c7c3"
expect "and the Java players stay on" "$(whitelisted)" "Grumm"
case "$(call "$SRV/lists" | field "[p['name'] for p in d['whitelist']['inGame']]")" in *Tim203*) fail "a list's Bedrock player is shown as added in game" ;; *) echo "ok: and is not shown as added in game" ;; esac
call -X DELETE "$LISTS/$EVENT/players/$TIM" >/dev/null
for _ in $(seq 1 20); do whitelisted | grep -q "\.Tim203" || break; sleep 1; done
case "$(whitelisted)" in *Tim203*) fail "a Bedrock player taken off a list stays on the whitelist" ;; *) echo "ok: a Bedrock player taken off a list is taken off the whitelist" ;; esac
expect "and the Java players stay on still" "$(whitelisted)" "Grumm"
# Kept in the settings, as Settings keeps a Bedrock player added in game:
# by that UUID. He is off the whitelist now; the image puts him back by it
# as the server next starts (under datapacks), where it would look the name
# the game has for him up with Mojang, which has no such player, and not
# start. One kept by that name, as Settings once kept one, does not stop
# it either.
set_spec '{"spec":{"whitelist":["00000000-0000-0000-0009-01f64f65c7c3",".Tim203"],"ops":["00000000-0000-0000-0009-01f64f65c7c3"]}}'
set_spec '{"spec":{"whitelistLists":null}}'
call -X DELETE "$LISTS/$EVENT" >/dev/null
# Its whitelist off again, as it was.
call -d '{"command":"whitelist off"}' "$SRV/console" >/dev/null

step "files"
echo "written by e2e" | call -X PUT --data-binary @- "$SRV/files/content?path=/e2e.txt" >/dev/null
expect "file round trip" "$(call "$SRV/files/content?path=/e2e.txt")" "written by e2e"
expect "managed server.properties" "$(call "$SRV/files/content?path=/server.properties")" "motd=e2e probe"
# A save from the editor is written only over the file it opened. A file
# of its own: e2e.txt is looked for as it is later.
# A file sent in parts, as a large one is: each after the one before, kept
# aside until it is whole, and then in place, where it never was in half.
FUP="$SRV/files/content?path=/e2e-parts.bin&upload=e2e-parts-one&size=12"
expect "a first part is taken" "$(printf 'part one,' | call -X PUT --data-binary @- "$FUP&offset=0&length=9")" '"received":9'
expect "and is not yet in place" "$(call -o /dev/null -w '%{http_code}' "$SRV/files/content?path=/e2e-parts.bin")" 404
expect "nor listed" "$(call "$SRV/files?path=/" | field "[e['name'] for e in d['entries'] if 'e2e-parts' in e['name']]")" "[]"
expect "a part out of turn says how much is there" "$(printf 'x' | call -X PUT --data-binary @- "$FUP&offset=3" | field "(d.get('code'), d.get('received'))")" "('offset', 9)"
expect "how much is there is said" "$(call "$SRV/files/upload?path=/e2e-parts.bin&upload=e2e-parts-one")" '"received":9'
# Given up on, what was sent goes.
GAVEUP="$SRV/files/content?path=/e2e-gaveup.bin&upload=e2e-parts-two&size=12"
expect "a part of one given up on is taken" "$(printf 'part one,' | call -X PUT --data-binary @- "$GAVEUP&offset=0")" '"received":9'
expect "and can be taken away" "$(call -o /dev/null -w '%{http_code}' -X DELETE "$SRV/files/upload?path=/e2e-gaveup.bin&upload=e2e-parts-two")" 204
expect "leaving nothing" "$(call "$SRV/files/upload?path=/e2e-gaveup.bin&upload=e2e-parts-two")" '"received":0'
expect "the last part puts it in place" "$(printf ' 2!' | call -X PUT --data-binary @- "$FUP&offset=9")" '"received":12'
expect "whole" "$(call "$SRV/files/content?path=/e2e-parts.bin")" "part one, 2!"
call -X DELETE "$SRV/files?path=/e2e-parts.bin" >/dev/null
echo "opened in the editor" | call -X PUT --data-binary @- "$SRV/files/content?path=/e2e-editor.txt" >/dev/null
tag=$(call -D - -o /dev/null "$SRV/files/content?path=/e2e-editor.txt" | tr -d '\r' | sed -n 's/^[Ee][Tt][Aa][Gg]: //p')
[ -n "$tag" ] || fail "a file that can be edited has no tag"
saved() { echo "$1" | call -o /dev/null -w '%{http_code}' -X PUT -H "If-Match: $tag" --data-binary @- "$SRV/files/content?path=/e2e-editor.txt"; }
expect "a save over the file it opened" "$(saved "saved from the editor")" 204
expect "a save over a file changed since it was opened" "$(saved "saved over a change")" 412
expect "the change is kept" "$(call "$SRV/files/content?path=/e2e-editor.txt")" "saved from the editor"
tag=$(call -D - -o /dev/null "$SRV/files/content?path=/e2e-editor.txt" | tr -d '\r' | sed -n 's/^[Ee][Tt][Aa][Gg]: //p')
big=$(head -c 2200000 /dev/zero | tr '\0' x | call -o /dev/null -w '%{http_code}' -X PUT -H "If-Match: $tag" --data-binary @- "$SRV/files/content?path=/e2e-editor.txt")
expect "a save from the editor over 2 MB is refused" "$big" 413
expect "and the file is as it was" "$(call "$SRV/files/content?path=/e2e-editor.txt")" "saved from the editor"
# A picture to look at is served as one, and never runs as a page.
printf '<svg xmlns="http://www.w3.org/2000/svg" width="8" height="8"><script>alert(1)</script></svg>' | call -X PUT --data-binary @- "$SRV/files/content?path=/e2e-icon.svg" >/dev/null
heads=$(call -D - -o /dev/null "$SRV/files/content?path=/e2e-icon.svg&view" | tr -d '\r')
expect "a picture to look at is one" "$heads" "Content-Type: image/svg+xml"
expect "that runs no script" "$heads" "sandbox"
expect "a picture read is only bytes" "$(call -D - -o /dev/null "$SRV/files/content?path=/e2e-icon.svg" | tr -d '\r')" "Content-Type: application/octet-stream"
call -X DELETE "$SRV/files?path=/e2e-icon.svg" >/dev/null

step "archives"
# A zip with all in one folder, as a world is, and one with what a Mac adds:
# opened where it is, into that folder.
zipped() { python3 -c '
import io, sys, zipfile
b = io.BytesIO()
with zipfile.ZipFile(b, "w") as z:
    for name in sys.argv[1:]:
        z.writestr(name, "x" if not name.endswith("/") else "")
sys.stdout.buffer.write(b.getvalue())' "$@"; }
zipped e2e-world/ e2e-world/level.dat e2e-world/region/r.0.0.mca __MACOSX/e2e-world/._level.dat | call -X PUT --data-binary @- "$SRV/files/content?path=/e2e-world.zip" >/dev/null
expect "an archive in one folder is opened into it" "$(call -X POST "$SRV/files/extract?path=/e2e-world.zip")" '"/e2e-world"'
expect "what was in it is there" "$(call "$SRV/files?path=/e2e-world/region")" '"r.0.0.mca"'
case "$(call "$SRV/files?path=/")" in *__MACOSX*) fail "what a Mac adds was opened too" ;; esac
expect "opened again, it is not written over" "$(call -o /dev/null -w '%{http_code}' -X POST "$SRV/files/extract?path=/e2e-world.zip")" 409
zipped a.yml b.yml | call -X PUT --data-binary @- "$SRV/files/content?path=/e2e-configs.zip" >/dev/null
expect "loose files are opened into a folder named after it" "$(call -X POST "$SRV/files/extract?path=/e2e-configs.zip")" '"/e2e-configs"'
expect "into it" "$(call "$SRV/files?path=/e2e-configs")" '"b.yml"'
# A folder, downloaded as a zip.
call "$SRV/files/archive?path=/e2e-world" > "$WORK/folder.zip"
python3 -c 'import sys, zipfile; n = zipfile.ZipFile(sys.argv[1]).namelist(); assert "e2e-world/region/r.0.0.mca" in n, n' "$WORK/folder.zip" || fail "a folder downloaded is not a zip of it"
echo "ok: a folder downloads as a zip of it"
# One whose name bsdtar would read otherwise: as another archive, "@name".
call -X POST "$SRV/files/mkdir?path=/@e2e-at" >/dev/null
echo at | call -X PUT --data-binary @- "$SRV/files/content?path=/@e2e-at/x.txt" >/dev/null
call "$SRV/files/archive?path=/@e2e-at" > "$WORK/at.zip"
python3 -c 'import sys, zipfile; n = zipfile.ZipFile(sys.argv[1]).namelist(); assert "@e2e-at/x.txt" in n, n' "$WORK/at.zip" || fail "a folder named @… is not zipped as itself"
echo "ok: a folder named @… is zipped as itself"
# Several picked together, in one zip.
call "$SRV/files/archive?path=/@e2e-at&path=/e2e-world.zip" > "$WORK/many.zip"
python3 -c 'import sys, zipfile; n = zipfile.ZipFile(sys.argv[1]).namelist(); assert "@e2e-at/x.txt" in n and "e2e-world.zip" in n, n' "$WORK/many.zip" || fail "several downloaded are not one zip of them"
echo "ok: several download as one zip"
call -X DELETE "$SRV/files?path=/@e2e-at" >/dev/null
# Moved into another folder, and not into itself.
expect "a folder is moved into another" "$(call -o /dev/null -w '%{http_code}' -X POST "$SRV/files/rename?path=/e2e-configs&to=/e2e-world/e2e-configs")" 204
expect "with what is in it" "$(call "$SRV/files?path=/e2e-world/e2e-configs")" '"a.yml"'
expect "a folder is not moved into itself" "$(call -X POST "$SRV/files/rename?path=/e2e-world&to=/e2e-world/e2e-configs/e2e-world")" "into itself"
expect "nor into a folder that is not there" "$(call -X POST "$SRV/files/rename?path=/e2e-world.zip&to=/no-such/e2e-world.zip")" "There is no folder"
# Found by name, whatever its case, anywhere; what a name can say is only
# looked for, not read as a pattern.
expect "a file is found by name" "$(call "$SRV/files/search?q=R.0.0")" '"/e2e-world/region/r.0.0.mca"'
expect "and says its name" "$(call "$SRV/files/search?q=R.0.0")" '"name":"r.0.0.mca"'
expect "a pattern is only looked for" "$(call "$SRV/files/search?q=*")" '"results":[]'
for p in /e2e-world /e2e-world.zip /e2e-configs.zip; do call -X DELETE "$SRV/files?path=$p" >/dev/null; done

step "how fast the game ticks"
# The panel asks every 30 seconds, over one connection it keeps open: the
# game logs each connection made to it, and asking over a new one each time
# would fill its log.
ticked() { call "$SRV/usage" | field "len([s for s in d['samples'] if 'tps' in s])"; }
# A sample can come without the time a tick takes, as when the game was
# asked in its first moments: one with both is waited for.
with_tick_time() { call "$SRV/usage" | field "len([s for s in d['samples'] if 'tps' in s and 'mspt' in s])"; }
for _ in $(seq 1 60); do [ "$(with_tick_time)" -gt 0 ] && break; sleep 2; done
if [ "$(with_tick_time)" -eq 0 ]; then
  echo "the game's answer to mspt: $(call -d '{"command":"mspt"}' "$SRV/console" | field "d.get('output')")" >&2
  fail "Paper never said how long a tick takes"
fi
expect "Paper says how fast it ticks, against 20 a second, and how long a tick takes" "$(call "$SRV/usage" | field "[(s['tps'] > 0, s['tickTarget'] == 20, s['mspt'] >= 0) for s in d['samples'] if 'tps' in s and 'mspt' in s][-1]")" "(True, True, True)"
connections() { call -f "$SRV/files/content?path=/logs/latest.log" | grep -c 'Thread RCON Client .* started' || true; }
# Over three samples, a sampler opening a connection for each would add
# three; one more is let pass, as the panel's other uses of the console
# (the lists it keeps, a command typed) may open one meanwhile.
before=$(ticked) made=$(connections)
for _ in $(seq 1 90); do [ "$(ticked)" -ge $((before + 3)) ] && break; sleep 2; done
[ "$(ticked)" -ge $((before + 3)) ] || fail "the game was not asked again three times"
[ $(( $(connections) - made )) -le 1 ] || fail "the game was asked over new connections: $made connections logged before three samples, $(connections) after"
echo "ok: asked again, over the same connection"

step "datapacks"
# restarted asks for a restart and waits it out: down first, then up.
restarted() {
  call -X POST "$SRV/restart" >/dev/null
  for _ in $(seq 1 90); do
    [ "$(call "$SRV" | field "d['status'].get('phase')")" != Running ] && break
    sleep 1
  done
  wait_phase Running
}
# One from a URL, which the image only ever adds: taking it off has to take
# its file away too, or the game goes on loading it.
mods=$(call "$SRV" | field "__import__('json').dumps(d['spec']['mods'])")
with=$(python3 -c 'import json, sys; m = json.loads(sys.argv[1]); m.append({"source": "url", "kind": "datapack", "project": sys.argv[2]}); print(json.dumps({"spec": {"mods": m}}))' "$mods" "$PACK")
set_spec "$with"
restarted
expect "a Bedrock player kept in the settings by UUID is put back as the server starts" "$(call "$SRV/files/content?path=/whitelist.json")" "00000000-0000-0000-0009-01f64f65c7c3"
expect "and made an operator" "$(call "$SRV/files/content?path=/ops.json")" "00000000-0000-0000-0009-01f64f65c7c3"
set_spec '{"spec":{"whitelist":null,"ops":null}}'
expect "a datapack from a URL is installed" "$(call -o /dev/null -w '%{http_code}' "$SRV/files/content?path=/world/datapacks/Veinminer-1.2.4.zip")" 200
expect "and enabled" "$(call -d '{"command":"datapack list enabled"}' "$SRV/console" | field "d['output']")" "Veinminer-1.2.4.zip"
set_spec "{\"spec\":{\"mods\":$mods}}"
expect "taken off, its file is removed" "$(call -o /dev/null -w '%{http_code}' "$SRV/files/content?path=/world/datapacks/Veinminer-1.2.4.zip")" 404
restarted
expect "and the game no longer has it" "$(call -d '{"command":"datapack list"}' "$SRV/console" | field "'Veinminer' not in d['output']")" True

step "resource pack"
# A pack uploaded to the panel is kept in the server's files and served to
# players' games, which fetch it with no session, at its hash.
make_packs
packed=$(call -X PUT --data-binary @"$WORK/pack.zip" "$SRV/resource-pack?name=e2e-pack.zip")
PACK_URL=$(echo "$packed" | field "d['spec']['resourcePack']['url']") || fail "no pack was taken: $packed"
expect "an uploaded pack is the server's, at its hash" "$(echo "$packed" | field "(d['spec']['resourcePack']['sha1'], d['spec']['resourcePack']['uploaded']['name'])")" "('$PACK_SHA', 'e2e-pack.zip')"
expect "and is made for the formats its pack.mcmeta says" "$(echo "$packed" | field "d['spec']['resourcePack'].get('formats')")" "{'min': 46, 'max': 46}"
expect "and served to anyone, as a game fetches it" "$(curl -sS "$PACK_URL" | python3 -c 'import hashlib,sys; print(hashlib.sha1(sys.stdin.buffer.read()).hexdigest())')" "$PACK_SHA"
expect "it is kept in the server's files" "$(call "$SRV/files/content?path=/.avsys/resource-pack-$PACK_SHA.zip" | python3 -c 'import hashlib,sys; print(hashlib.sha1(sys.stdin.buffer.read()).hexdigest())')" "$PACK_SHA"
expect "a pack a folder down is refused, saying so" "$(call -X PUT --data-binary @"$WORK/nested.zip" "$SRV/resource-pack?name=nested.zip" | field "d['message']")" "inside the folder E2E Pack"
restarted
expect "the game offers it to players" "$(call "$SRV/files/content?path=/server.properties" | python3 -c 'import sys; p = dict(l.split("=", 1) for l in sys.stdin.read().replace("\\:", ":").splitlines() if "=" in l and not l.startswith("#")); print(p.get("resource-pack"), p.get("resource-pack-sha1"))')" "$PACK_URL $PACK_SHA"
game_clean "and reads all that was written for the pack, its prompt too"
expect "and it is taken away again" "$(call -X DELETE "$SRV/resource-pack" | field "d['spec'].get('resourcePack')")" None
expect "with its file" "$(call -o /dev/null -w '%{http_code}' "$SRV/files/content?path=/.avsys/resource-pack-$PACK_SHA.zip")" 404

step "resource packs joined into one"
# Several packs, in order, the top one first: the panel joins them into one,
# which it serves, and joins them again when the order changes.
call -X PUT --data-binary @"$WORK/pack.zip" "$SRV/resource-pack?name=e2e-pack.zip" >/dev/null
stack=$(call -X POST --data-binary @"$WORK/pack2.zip" "$SRV/resource-packs?name=two.zip")
expect "a second pack goes on top of the one it had" "$(echo "$stack" | field "[p['sha1'] for p in d['spec']['resourcePack']['stack']]")" "['$PACK2_SHA', '$PACK_SHA']"
JOINED_URL=$(echo "$stack" | field "d['spec']['resourcePack']['url']")
JOINED_SHA=$(echo "$stack" | field "d['spec']['resourcePack']['sha1']")
expect "the pack joined is served at its hash" "$(curl -sS "$JOINED_URL" | python3 -c 'import hashlib,sys; print(hashlib.sha1(sys.stdin.buffer.read()).hexdigest())')" "$JOINED_SHA"
joined_lang() { curl -sS "$1" | python3 -c 'import io,json,sys,zipfile; d=json.load(zipfile.ZipFile(io.BytesIO(sys.stdin.buffer.read())).open("assets/minecraft/lang/en_us.json")); print(d["menu.singleplayer"], d["menu.multiplayer"])'; }
expect "with what both say, the top one's where both say it" "$(joined_lang "$JOINED_URL")" "two two"
expect "and every pack's file is kept in the server's files" "$(call -o /dev/null -w '%{http_code}' "$SRV/files/content?path=/.avsys/resource-pack-$PACK_SHA.zip") $(call -o /dev/null -w '%{http_code}' "$SRV/files/content?path=/.avsys/resource-pack-$JOINED_SHA.zip")" "200 200"
turned=$(call -X PUT -d '{"order":["'"$PACK_SHA"'","'"$PACK2_SHA"'"]}' "$SRV/resource-packs")
TURNED_URL=$(echo "$turned" | field "d['spec']['resourcePack']['url']")
expect "put the other way up, it is joined again" "$(joined_lang "$TURNED_URL")" "e2e two"
expect "and the pack joined before is gone from its files" "$(call -o /dev/null -w '%{http_code}' "$SRV/files/content?path=/.avsys/resource-pack-$JOINED_SHA.zip")" 404
expect "with none left, it has none" "$(call -X PUT -d '{"order":[]}' "$SRV/resource-packs" | field "d['spec'].get('resourcePack')")" None
expect "and none of their files" "$(call -o /dev/null -w '%{http_code}' "$SRV/files/content?path=/.avsys/resource-pack-$PACK2_SHA.zip")" 404
# One picked from Modrinth says which project and version it is, and stops
# saying so once it is given another address.
picked=$(call -X PATCH -d '{"spec":{"resourcePack":{"url":"https://cdn.modrinth.com/data/e2e/pack.zip","sha1":"'"$PACK_SHA"'","project":{"source":"modrinth","id":"e2e-pack","version":"v1","versionName":"1.0","title":"E2E Pack"}}}}' "$SRV")
expect "a pack picked from Modrinth says which" "$(echo "$picked" | field "(d['spec']['resourcePack']['project']['id'], d['spec']['resourcePack']['project']['versionName'])")" "('e2e-pack', '1.0')"
expect "given another address, it is no longer the project's" "$(call -X PATCH -d '{"spec":{"resourcePack":{"url":"https://example.org/pack.zip"}}}' "$SRV" | field "d['spec']['resourcePack'].get('project')")" None
call -X DELETE "$SRV/resource-pack" >/dev/null

step "a sleeping server's map"
# While a server sleeps, the panel answers on its extra ports in the game's
# place: a browser opening a map is told the server is starting, and that
# wakes it. Once its game runs, the port reaches the game's pod again.
if [ -n "${AVSYS_E2E_NODE_IP:-}" ]; then
  set_spec '{"spec":{"ports":[{"name":"map","port":8100,"protocol":"TCP"}],"sleep":{"enabled":true,"idleMinutes":1}}}'
  MAP=$(public_port map)
  wait_phase Sleeping
  echo "ok: idle for a minute, it sleeps"
  expect "a browser opening its map is told it is starting" "$(portping http "$MAP")" "Starting up. This page reloads in a moment."
  wait_until Starting
  echo "ok: and that wakes it"
  set_spec '{"spec":{"sleep":{"enabled":false}}}'
  wait_phase Running
  for _ in $(seq 1 30); do
    case "$(probe_port http "$MAP")" in *"Starting up"*) sleep 1 ;; *) break ;; esac
  done
  # Nothing in the game's pod listens on it.
  case "$(probe_port http "$MAP")" in *"Starting up"*) fail "running, its map's port is still answered for it" ;; esac
  echo "ok: running, its port reaches its pod again"
  set_spec '{"spec":{"ports":[]}}'
else
  echo "skip: reaching an extra port needs a node's address"
fi

fi

# What people do to it: starting, stopping and restarting, at any moment.
if part lifecycle; then

step "a stop while the game loads"
# Restarted, and stopped while it is coming up again. Told to stop while it
# loads, the game would fail to, and be killed a minute later: it is let
# finish loading and then stopped, saying so meanwhile, and nothing starts
# it after.
act restart
for _ in $(seq 1 60); do
  [ "$(call "$SRV" | field "d['status'].get('phase')")" = Starting ] && break
  sleep 1
done
# Into its loading: the container started again, which takes a moment.
sleep 4
asked=$(date +%s)
expect "a stop is taken while it starts" "$(call -X POST "$SRV/stop" | field "d['spec']['state']")" Stopped
# While it waits for the game to load it says so. Once loaded, the game
# saves and stops as it always does, in a few seconds: one told to stop
# while it loaded would fail to, and be killed a minute later.
said=""
loaded=$asked
for _ in $(seq 1 300); do
  now=$(call "$SRV" | field "(d['status'].get('phase'), d['status'].get('message') or '')")
  case "$now" in
    *Stopped*) break ;;
    *"still loading"*) said=1; loaded=$(date +%s) ;;
  esac
  sleep 1
done
wait_phase Stopped
took=$(($(date +%s) - loaded))
[ "$took" -lt 40 ] || fail "once loaded, the game took ${took}s to stop, as long as one that is killed"
echo "ok: and it is stopped once loaded, ${took}s after"
# Caught loading, as it is a few seconds into a start, it said so.
[ -n "$said" ] || [ $(($(date +%s) - asked)) -lt 8 ] || fail "a stop that waited never said why"
echo "ok: and says what it waits for"
sleep 15
expect "and it stays stopped" "$(call "$SRV" | field "(d['spec']['state'], d['status'].get('phase'))")" "('Stopped', 'Stopped')"
stopped_clean "and the game it stopped saved and stopped cleanly"
act start
wait_phase Running
echo "ok: and starts again when asked"

step "actions one after another"
# What people do: a button pressed again before the last one took, the
# opposite asked for at once, settings changed while it starts. Each ends
# as the last thing asked, stays so, and the game is never killed or left
# with something it could not read.
act restart
wait_until Starting
act restart
wait_phase Running
stays Running 10
expect "restarted again while it starts, it ends running, and answers" "$(call -d '{"command":"list"}' "$SRV/console" | field "d['output']")" "players online"
# Started again, it asks Paper's site for a newer build of the same game
# version, and when the site does not answer, starts on the build it has:
# a restart does not fail with that site.
if [ -n "${AVSYS_E2E_CONTAINER_LOG:-}" ]; then
  started=$(sh -c "$AVSYS_E2E_CONTAINER_LOG" container-log "$ORG" probe 2>/dev/null)
  case "$started" in
    *"[avsys] Paper's site answers: looking for a newer build of 1.21.4 than paper-1.21.4-"*) echo "ok: a restart looks for a newer build of its version" ;;
    *"[avsys] Paper's site does not answer: starting on the installed paper-1.21.4-"*) echo "ok: a restart starts on the build it has, Paper's site not answering" ;;
    *) fail "a restart neither looked for a newer build nor started on the one it has" ;;
  esac
  case "$started" in *"Failed to download paper"*) fail "and the image failed to fetch Paper" ;; esac
  # And asks Modrinth about the plugins it has, or starts with them.
  case "$started" in
    *"[avsys] Modrinth answers: checking the installed "*) echo "ok: a restart checks its plugins with Modrinth" ;;
    *"[avsys] Modrinth does not answer: starting with the installed "*) echo "ok: a restart starts with the plugins it has, Modrinth not answering" ;;
    *) fail "a restart neither checked its plugins with Modrinth nor started with the ones it has" ;;
  esac
else
  echo "skipped: the game's own container log is not available to this run"
fi
game_clean "with nothing in its log"
earlier_clean "nor in the log of the run the second restart cut short"

if [ -n "${AVSYS_E2E_CONTAINER_LOG:-}" ]; then
  step "a restart while Paper's site and Modrinth do not answer"
  # Asked to ask sites that answer nothing, it starts on the build and the
  # plugins it has, and fetches nothing.
  set_spec '{"spec":{"env":[{"name":"AVSYS_PAPER_API","value":"http://127.0.0.1:9"},{"name":"MODRINTH_API_BASE_URL","value":"http://127.0.0.1:9"}]}}'
  act restart
  for _ in $(seq 1 90); do [ "$(phase_now)" != Running ] && break; sleep 1; done
  wait_phase Running
  started=$(sh -c "$AVSYS_E2E_CONTAINER_LOG" container-log "$ORG" probe 2>/dev/null)
  expect "it starts on the build it has" "$started" "[avsys] Paper's site does not answer: starting on the installed paper-1.21.4-"
  case "$started" in *"Downloaded /data/paper-"* | *"Failed to download paper"*) fail "and the image fetched Paper anyway" ;; esac
  expect "and with the plugins it has" "$started" "[avsys] Modrinth does not answer: starting with the installed "
  case "$started" in *"Downloaded /data/plugins/"* | *"'modrinth' command failed"*) fail "and the image fetched its plugins anyway" ;; esac
  echo "ok: without fetching them"
  plugins=$(call -d '{"command":"plugins"}' "$SRV/console" | field "d['output']")
  expect "LuckPerms is loaded" "$plugins" LuckPerms
  expect "WorldEdit is loaded" "$plugins" WorldEdit
  game_clean "and its log is clean"
  # Its next start is as before.
  set_spec '{"spec":{"env":null}}'
fi

act stop
act start
settled
wait_phase Running
stays Running 10
echo "ok: stopped and started again at once, it ends running"

act stop
wait_phase Stopped
act start
act stop
settled
wait_phase Stopped
stays Stopped 15
echo "ok: started and stopped again at once, it ends stopped, and stays so"
stopped_clean "and the game it stopped saved and stopped cleanly"

act start
wait_until Starting
set_spec '{"spec":{"properties":{"motd":"changed while starting"}}}'
settled
wait_phase Running
# Changed before its game began, it starts with them; after, they are for
# its next start, and say so.
if [ "$(call "$SRV" | field "d['status'].get('pendingRestart', False)")" = True ]; then
  echo "ok: settings changed once its game had begun are for its next start"
  act restart
  for _ in $(seq 1 90); do [ "$(phase_now)" != Running ] && break; sleep 1; done
  wait_phase Running
fi
expect "settings changed while it starts are in place once it runs" "$(call "$SRV/files/content?path=/server.properties")" "motd=changed while starting"
set_spec '{"spec":{"properties":{"motd":"e2e probe"}}}'
act restart
for _ in $(seq 1 90); do [ "$(phase_now)" != Running ] && break; sleep 1; done
wait_phase Running
game_clean "and the game read them"

fi

# What is kept of it: snapshots, copies, moves, and the server deleted and
# brought back.
if part history; then

# Run by itself, what the parts before would have left.
if [ "$PART" = history ]; then
  echo "written by e2e" | call -X PUT --data-binary @- "$SRV/files/content?path=/e2e.txt" >/dev/null
  make_packs
fi

step "snapshots"
snap=$(call -X POST "$SRV/snapshots?wait=true")
SNAP=$(echo "$snap" | field "d['id']") || fail "no snapshot was taken: $snap"
expect "a running server is snapshotted" "$(echo "$snap" | field "(d['server'], d['trigger'], d['version'], d['loader'], d['files'] > 10)")" "('probe', 'manual', '1.21.4', 'paper', True)"
expect "the game goes back to saving" "$(call -d '{"command":"save-on"}' "$SRV/console" | field "d['output']")" "already turned on"

step "a running server's world downloaded"
# Read as the game holds its saves, as for a snapshot, and sent as a
# single-player save: Paper's Nether and End, kept beside the world, in it.
began=$(date +%s)
expect "a running server's world is downloaded" "$(call -o "$WORK/probe-world.zip" -w '%{http_code} %{content_type}' "$SRV/world/archive")" "200 application/zip"
took=$(($(date +%s) - began))
[ "$took" -le 60 ] || fail "the world took ${took}s to download"
echo "ok: in ${took}s"
expect "as a whole save, in a folder named after the server" "$(python3 -c '
import sys, zipfile
z = zipfile.ZipFile(sys.argv[1])
names = z.namelist()
print(z.testzip() is None, "probe/level.dat" in names, any(n.startswith("probe/region/") for n in names),
      any(n.startswith("probe/DIM-1/") for n in names), any(n.startswith("probe/DIM1/") for n in names),
      all(n.startswith("probe/") for n in names), any("world_nether" in n for n in names))
' "$WORK/probe-world.zip")" "True True True True True True False"
expect "and the game saves again after" "$(call -d '{"command":"save-on"}' "$SRV/console" | field "d['output']")" "already turned on"

# Change a file, add one, and take away a plugin, then go back.
echo "changed after the snapshot" | call -X PUT --data-binary @- "$SRV/files/content?path=/e2e.txt" >/dev/null
echo "not in the snapshot" | call -X PUT --data-binary @- "$SRV/files/content?path=/stray.txt" >/dev/null
set_spec '{"spec":{"mods":[{"source":"modrinth","kind":"plugin","project":"luckperms"}]}}'
# A shell open to its files while they are put back could write among the
# restored ones: the restore ends it, however it was opened. On a server
# that is stopped already, which stopping it again does not do.
call -X POST "$SRV/stop" >/dev/null
wait_phase Stopped
ssh-keygen -q -t ed25519 -N '' -f "$WORK/restore-key" -C avsys-e2e-restore
RESTORE_KEY=$(call -d "{\"name\":\"e2e-restore\",\"publicKey\":\"$(cat "$WORK/restore-key.pub")\"}" "$API/me/ssh-keys" | field "d['id']")
ssh -n -i "$WORK/restore-key" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR \
  -p "$SSH_PORT" "probe.$ORG@$(echo "$AVSYS_URL" | sed -E 's#^[a-z]+://##; s#[:/].*$##')" 'sleep 900' >/dev/null 2>&1 &
held=$!
sleep 5
kill -0 "$held" 2>/dev/null || fail "a shell could not be opened before the restore"
restored=$(call -X POST "$SRV/snapshots/$SNAP/restore?wait=true")
expect "a restore is accepted" "$(echo "$restored" | field "d['id'] == '$SNAP'")" True
for _ in $(seq 1 20); do kill -0 "$held" 2>/dev/null || break; sleep 1; done
if kill -0 "$held" 2>/dev/null; then
  kill "$held"
  fail "a shell open before the restore was still open after it"
fi
echo "ok: a shell open to its files is ended by the restore"
call -X DELETE "$API/me/ssh-keys/$RESTORE_KEY" >/dev/null
expect "a server stopped before the restore stays stopped" "$(call "$SRV" | field "d['spec']['state']")" Stopped
# Its world deleted while it is stopped, from Settings: a new world in its
# place, asked for with nothing of its own. A snapshot is taken first, and
# the next start makes a new world as the server's settings say.
old_seed=$(call "$SRV/world" | field "d.get('seed')")
set_spec '{"spec":{"properties":{"motd":"e2e probe","level-seed":"20261117"}}}'
expect "a stopped server's world is deleted" "$(call -o /dev/null -w '%{http_code}' -X PUT "$SRV/import?world=new&replace=true")" 202
for _ in $(seq 1 120); do [ "$(call "$SRV/operation")" = null ] && break; sleep 1; done
expect "and is gone" "$(call -o /dev/null -w '%{http_code}' "$SRV/files/content?path=/world/level.dat")" 404
expect "with a snapshot taken first" "$(call "$SRV/snapshots" | field "len([s for s in d['snapshots'] if s['trigger'] == 'pre-replace'])")" 1
expect "and says its world is new, from the server's seed" "$(call "$SRV" | field "(d['spec']['worldOrigin']['kind'], d['spec']['worldOrigin'].get('seed'))")" "('new', '20261117')"
call -X POST "$SRV/start" >/dev/null
wait_phase Running
call -d '{"command":"save-all flush"}' "$SRV/console" >/dev/null
expect "the next start makes a new world with that seed" "$(call "$SRV/world" | field "(d['exists'], d.get('seed'), d.get('seed') != '$old_seed')")" "(True, '20261117', True)"
expect "a changed file is put back" "$(call "$SRV/files/content?path=/e2e.txt")" "written by e2e"
expect "a file added since is removed" "$(call -o /dev/null -w '%{http_code}' "$SRV/files/content?path=/stray.txt")" 404
expect "the settings come back with the files" "$(call "$SRV" | field "sorted(m['project'] for m in d['spec']['mods'])")" "['luckperms', 'worldedit']"
# The game started again, and packed the log of its run before.
earlier=$(call "$SRV/logs" | field "[l['name'] for l in d['logs'] if l['kind'] == 'log'][0]") || fail "no earlier run is listed"
expect "the run before a restart is listed" "$(call "$SRV/logs" | field "(d['logs'][0]['name'], d['logs'][0]['kind'])")" "('logs/latest.log', 'current')"
expect "and reads unpacked, to where it got going" "$(call "$SRV/logs/file?name=$earlier" | field "any('Done (' in l['text'] for l in d['lines'])")" True
expect "and is searched where it is" "$(call "$SRV/logs/file?name=$earlier&q=Done%20(" | field "all('Done (' in l['text'] for l in d['lines'] if l.get('match')) and len(d['lines']) > 0")" True
expect "nothing but the game's logs is read" "$(call -o /dev/null -w '%{http_code}' "$SRV/logs/file?name=logs/../server.properties")" 400
expect "the plugin runs again" "$(call -d '{"command":"plugins"}' "$SRV/console" | field "d['output']")" WorldEdit
listed=$(call "$SRV/snapshots")
expect "what was there before the restore is kept too, and the world before it was deleted" "$(echo "$listed" | field "sorted(s['trigger'] for s in d['snapshots'])")" "['manual', 'pre-replace', 'pre-restore']"
expect "the server shows its last snapshot" "$(call "$SRV" | field "d['status']['snapshots'].get('error', '') == '' and len(d['status']['snapshots']['lastID']) == 64")" True

step "ssh"
ssh-keygen -q -t ed25519 -N '' -f "$WORK/key" -C avsys-e2e
KEY_ID=$(call -d "{\"name\":\"e2e\",\"publicKey\":\"$(cat "$WORK/key.pub")\"}" "$API/me/ssh-keys" | field "d['id']")
ssh_host=$(echo "$AVSYS_URL" | sed -E 's#^[a-z]+://##; s#[:/].*$##')
out=$(ssh -i "$WORK/key" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR \
  -p "$SSH_PORT" "probe.$ORG@$ssh_host" 'pwd; cat /data/e2e.txt; mc run list; echo "say hello from a shell" | mc console 2>&1 | tail -3')
expect "shell lands in the server directory" "$out" /data
expect "shell sees the same files" "$out" "written by e2e"
expect "mc helper reaches the game" "$out" "players online"
expect "mc console types at the server console and shows the log" "$out" "[Server] hello from a shell"
# While a terminal is open, the panel keeps the server's commands in it, and
# mc console completes from them as the panel's Console does.
completes=$(ssh -i "$WORK/key" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR \
  -p "$SSH_PORT" "probe.$ORG@$ssh_host" 'for i in $(seq 60); do mc complete "time s" 2>/dev/null | grep -qx set && { echo completes; exit; }; sleep 2; done; echo "no list of commands"') || true
expect "the terminal's console completes commands" "$completes" completes
# What someone installs for themselves goes in their home, which is on the
# server's storage, and is found; what would need root says what to do instead.
own=$(ssh -i "$WORK/key" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR \
  -p "$SSH_PORT" "probe.$ORG@$ssh_host" 'mkdir -p ~/.local/bin && printf "#!/bin/sh\necho a tool of my own\n" > ~/.local/bin/mytool && chmod +x ~/.local/bin/mytool && bash -lc mytool; python3 -c "print(6 * 7)"; sudo true 2>&1 | head -1; apt-get -o APT::Color=0 install nothing 2>&1 | head -1; echo "restic is $(command -v restic)"' 2>&1) || true
expect "a program put in ~/.local/bin is found by a login shell" "$own" "a tool of my own"
# A plain command, which is how the panel runs restic here, does not look there.
expect "the panel's own commands do not look in anyone's home" "$own" "restic is /usr/local/bin/restic"
expect "python is there" "$own" "42"
expect "sudo and apt say why not, and what to do instead" "$own" "There is no root in a server's workspace"
# Someone opening a terminal is told what they can do there; a command run
# over ssh, as rsync and scripts are, is not.
hello=$(printf 'exit\n' | ssh -tt -i "$WORK/key" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR \
  -p "$SSH_PORT" "probe.$ORG@$ssh_host" 2>&1) || true
expect "a terminal says what it can do" "$hello" "mc console"
plain=$(ssh -i "$WORK/key" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR \
  -p "$SSH_PORT" "probe.$ORG@$ssh_host" 'echo plain' 2>&1) || true
if [ "$plain" = plain ]; then echo "ok: a command over ssh gets only its own output"; else fail "a command over ssh got more than its own output: $plain"; fi
told=$(ssh -n -i "$WORK/key" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR \
  -p "$SSH_PORT" "probe.$ORG@$ssh_host" 'sudo true' 2>&1) || true
expect "and point to tools" "$told" "tools install <name>"
# A program installed into one's home without root, found by a login shell,
# and taken out again with what was downloaded for it.
installed=$(ssh -n -i "$WORK/key" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR \
  -p "$SSH_PORT" "probe.$ORG@$ssh_host" 'tools install ripgrep >/tmp/tools.log 2>&1; bash -lc "rg --version" | head -1; tools remove ripgrep >/dev/null 2>&1; bash -lc "command -v rg || echo gone"; du -s ~/.local/mamba 2>/dev/null | cut -f1; tail -3 /tmp/tools.log' 2>&1) || true
case "$installed" in
  *ripgrep*gone*) echo "ok: tools installs a program into one's home, and takes it out again" ;;
  *[Dd]ownload*|*resolve*|*[Cc]onnection*) echo "note: conda-forge could not be reached, so tools was not tried: $installed" ;;
  *) fail "tools did not install and remove a program: $installed" ;;
esac
# What a command says on stderr reaches whoever ran it, though nothing came
# on stdout before: the gateway once ended the output first, losing it.
for _ in 1 2 3 4 5; do
  said=$(ssh -n -i "$WORK/key" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR \
    -p "$SSH_PORT" "probe.$ORG@$ssh_host" 'ls /no-such-dir' 2>&1) || true
  case "$said" in *"No such file or directory"*) ;; *) fail "a command's error did not come through the gateway: '$said'" ;; esac
done
echo "ok: a command's errors come through, every time"
# A big file both ways with rsync, as a world is copied in and out, whole and
# in good time: the gateway once stalled partway through such a copy.
SSH_E="ssh -i $WORK/key -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -p $SSH_PORT"
head -c 200000000 /dev/urandom > "$WORK/big.bin"
started=$(date +%s)
timeout 180 rsync -a -e "$SSH_E" "$WORK/big.bin" "probe.$ORG@$ssh_host:e2e-big.bin" || fail "rsync of 200 MB into the server failed or stalled"
timeout 180 rsync -a -e "$SSH_E" "probe.$ORG@$ssh_host:e2e-big.bin" "$WORK/big-back.bin" || fail "rsync of 200 MB out of the server failed or stalled"
took=$(($(date +%s) - started))
sums=$(python3 -c 'import hashlib,sys; print(len({hashlib.sha256(open(p,"rb").read()).hexdigest() for p in sys.argv[1:]}))' "$WORK/big.bin" "$WORK/big-back.bin")
[ "$sums" = 1 ] || fail "200 MB copied in and out with rsync came back different"
[ "$took" -le 120 ] || fail "200 MB in and out with rsync took ${took}s"
$SSH_E -n "probe.$ORG@$ssh_host" 'rm -f e2e-big.bin' || true
rm -f "$WORK/big.bin" "$WORK/big-back.bin"
echo "ok: rsync copies 200 MB in and out whole, in ${took}s"
# What someone leaves running when their ssh goes away is hung up on, as a
# terminal's is, and not left behind in the workspace.
$SSH_E -n "probe.$ORG@$ssh_host" 'sleep 3003' >/dev/null 2>&1 &
held=$!
for _ in $(seq 1 20); do
  $SSH_E -n "probe.$ORG@$ssh_host" 'pgrep -fx "sleep 3003"' >/dev/null 2>&1 && break
  sleep 1
done
kill -9 "$held" 2>/dev/null || true
left=yes
for _ in $(seq 1 20); do
  if ! $SSH_E -n "probe.$ORG@$ssh_host" 'pgrep -fx "sleep 3003"' >/dev/null 2>&1; then left=; break; fi
  sleep 1
done
[ -z "$left" ] || fail "a command was left running in the workspace after its ssh was killed"
echo "ok: a command is hung up on when its ssh goes away"
# A command that leaves something running behind it, holding its output,
# still ends its ssh.
said=$(timeout 60 $SSH_E -n "probe.$ORG@$ssh_host" 'sleep 3004 & echo started' 2>&1) || fail "ssh did not end when its command did: '$said'"
expect "a command that leaves something running ends its ssh" "$said" started
$SSH_E -n "probe.$ORG@$ssh_host" 'pkill -fx "sleep 3004"' >/dev/null 2>&1 || true

fi

# Servers of their own: imported, placed on a node and moved, and given files
# from this computer.
if part servers; then

step "import"
# An existing server's folder, packed on another host, is unpacked into a new
# server made stopped: kept as it was but for what belonged to the old host.
python3 - "$WORK" <<'PY'
import gzip, io, sys, tarfile
def add(t, name, data=b"x"):
    i = tarfile.TarInfo(name); i.size = len(data); t.addfile(i, io.BytesIO(data))
with tarfile.open(sys.argv[1] + "/import.tar.gz", "w:gz") as t:
    add(t, "Old/server.properties", b"motd=From elsewhere\nlevel-name=Drehmal\nlevel-seed=5\nserver-port=25599\nserver-ip=10.0.0.5\nenable-rcon=true\n")
    add(t, "Old/Drehmal/level.dat"); add(t, "Old/Drehmal/session.lock"); add(t, "Old/Drehmal_nether/level.dat")
    add(t, "Old/plugins/Foo.jar"); add(t, "Old/logs/2026-01-02-1.log.gz", gzip.compress(b"[12:00:00] [Server thread/INFO]: Done (1.0s)!\n")); add(t, "Old/crash-reports/crash-2026-01-02_12.00.00-server.txt", b"---- Minecraft Crash Report ----\n"); add(t, "Old/start.sh")
    add(t, "Old/ops.json", b'[{"uuid":"853c80ef-3c37-49fd-aa49-938b674adae6","name":"jeb_","level":2,"bypassesPlayerLimit":false}]')
    add(t, "Old/whitelist.json", b'[{"uuid":"069a79f4-44e9-4726-a5be-fca90e38aaf5","name":"Notch"}]')
with tarfile.open(sys.argv[1] + "/escape.tar", "w") as t:
    add(t, "Old/server.properties"); add(t, "../../escaped.txt")
with tarfile.open(sys.argv[1] + "/save.tar.gz", "w:gz") as t:
    add(t, "saves/My World/level.dat"); add(t, "saves/My World/session.lock")
    add(t, "saves/My World/region/r.0.0.mca"); add(t, "saves/My World/DIM-1/region/r.0.0.mca")
with tarfile.open(sys.argv[1] + "/other.tar.gz", "w:gz") as t:
    add(t, "Other/level.dat"); add(t, "Other/region/r.1.1.mca")
PY
IMPORTED=$API/orgs/$ORG/servers/imported
call -d '{"name":"imported","spec":{"eula":true,"loader":"paper","version":"1.21.4","state":"Stopped","ops":["jeb_"],"resources":{"memory":"1Gi"},"storage":{"size":"1Gi"}}}' "$API/orgs/$ORG/servers" >/dev/null
refused=$(call -X PUT --data-binary "@$WORK/escape.tar" "$IMPORTED/import?root=Old&wait=true")
expect "an archive with a path out of its folder is refused" "$(echo "$refused" | field "d['message']")" "Could not unpack the archive"
expect "and nothing of it is kept" "$(call -o /dev/null -w '%{http_code}' "$IMPORTED/files/content?path=/server.properties")" 404
expect "nor is the game started on what an import left" "$(call -X POST "$IMPORTED/start" | field "d['code']")" import_incomplete
expect "a new server's world is one the game makes" "$(call "$IMPORTED" | field "d['spec']['worldOrigin']['kind']")" new
imported=$(call -X PUT --data-binary "@$WORK/import.tar.gz" "$IMPORTED/import?root=Old&players=listed&file=import.tar.gz&wait=true")
expect "a server's folder is imported" "$(echo "$imported" | field "d['name']")" imported
expect "and its world is said to come with it" "$(call "$IMPORTED" | field "(d['spec']['worldOrigin']['kind'], d['spec']['worldOrigin']['file'])")" "('archive', 'import.tar.gz')"
expect "what its world says of itself is read" "$(call "$IMPORTED/world" | field "(d['level'], d['exists'])")" "('world', True)"
listing=$(call "$IMPORTED/files?path=/" | field "sorted(f['name'] for f in d['entries'])")
expect "its world is the one the game opens" "$listing" "'world', 'world_nether'"
expect "its plugins come with it" "$(call -o /dev/null -w '%{http_code}' "$IMPORTED/files/content?path=/plugins/Foo.jar")" 200
oldlogs=$(call "$IMPORTED/logs" | field "sorted((l['name'], l['kind']) for l in d['logs'])")
expect "its earlier logs and crash reports are read in the console" "$oldlogs" "[('crash-reports/crash-2026-01-02_12.00.00-server.txt', 'crash'), ('logs/2026-01-02-1.log.gz', 'log')]"
expect "and read unpacked" "$(call "$IMPORTED/logs/file?name=logs/2026-01-02-1.log.gz" | field "d['lines'][0]['text']")" "Done (1.0s)!"
case "$listing" in *start.sh*|*Drehmal*|*.avsys/import*) fail "what belonged to the old host was kept: $listing" ;; esac
# Its operators and whitelist were read into its settings, and changed
# there: one kept keeps their level, one taken out is gone from the files.
expect "an operator kept keeps their level" "$(call "$IMPORTED/files/content?path=/ops.json" | tr -d ' \n')" '"level":2'
case "$(call "$IMPORTED/files/content?path=/whitelist.json")" in *Notch*) fail "a player taken out of the whitelist was kept in its file" ;; *) echo "ok: a player taken out is gone from its file" ;; esac
expect "a world left open there is not locked here" "$(call -o /dev/null -w '%{http_code}' "$IMPORTED/files/content?path=/world/session.lock")" 404
props=$(call "$IMPORTED/files/content?path=/server.properties")
expect "its settings are kept" "$props" "motd=From elsewhere"
case "$props" in *server-port*|*server-ip*|*enable-rcon*|*level-name*) fail "the old host's settings were kept: $props" ;; esac
expect "and it is let start" "$(call "$IMPORTED" | field "d['status'].get('message', '')")" ""
expect "a server with files is not imported into" "$(call -X PUT --data-binary "@$WORK/import.tar.gz" "$IMPORTED/import?root=Old" | field "d['code']")" has_files
call -X DELETE "$IMPORTED?snapshot=false" >/dev/null
# Without its world, for a new one or another: the rest of it comes, and
# its world does not, nor the seed that world was made with.
BARE=$API/orgs/$ORG/servers/imported-bare
call -d '{"name":"imported-bare","spec":{"eula":true,"loader":"paper","version":"1.21.4","state":"Stopped","resources":{"memory":"1Gi"},"storage":{"size":"1Gi"}}}' "$API/orgs/$ORG/servers" >/dev/null
call -X PUT --data-binary "@$WORK/import.tar.gz" "$BARE/import?root=Old&world=none&players=listed&wait=true" >/dev/null
expect "a server's folder without its world has a new one" "$(call "$BARE" | field "(d['spec']['worldOrigin']['kind'], d['spec']['worldOrigin'].get('seed'))")" "('new', None)"
expect "which the game has not made yet" "$(call "$BARE/world" | field "d['exists']")" False
expect "a server's folder is imported without its world" "$(call -o /dev/null -w '%{http_code}' "$BARE/files/content?path=/world/level.dat") $(call -o /dev/null -w '%{http_code}' "$BARE/files/content?path=/world_nether/level.dat") $(call -o /dev/null -w '%{http_code}' "$BARE/files/content?path=/plugins/Foo.jar")" "404 404 200"
case "$(call "$BARE/files/content?path=/server.properties")" in *level-seed*) fail "the seed of the world left out was kept" ;; *) echo "ok: not with the seed of the world left out" ;; esac
call -X PUT --data-binary "@$WORK/save.tar.gz" "$BARE/import?root=saves%2FMy%20World&world=true&file=save.tar.gz&wait=true" >/dev/null
expect "and the world given it is said to be uploaded" "$(call "$BARE" | field "(d['spec']['worldOrigin']['kind'], d['spec']['worldOrigin']['file'])")" "('upload', 'save.tar.gz')"
expect "and is given another" "$(call -o /dev/null -w '%{http_code}' "$BARE/files/content?path=/world/region/r.0.0.mca") $(call -o /dev/null -w '%{http_code}' "$BARE/files/content?path=/plugins/Foo.jar")" "200 200"
call -X DELETE "$BARE?snapshot=false" >/dev/null
# A world of one's own, a single-player save here, becomes a new server's:
# with its Nether beside it, where Paper keeps one.
OWN=$API/orgs/$ORG/servers/own-world
call -d '{"name":"own-world","spec":{"eula":true,"loader":"paper","version":"1.21.4","state":"Stopped","resources":{"memory":"1Gi"},"storage":{"size":"1Gi"}}}' "$API/orgs/$ORG/servers" >/dev/null
# Sent in parts, as the page sends it, under a name of its own: the first
# waits for its volume, a part out of turn is turned down with how much is
# there, a part cut short is taken off again, and another upload cannot
# write over this one.
UP=e2e-upload-one
size=$(wc -c < "$WORK/save.tar.gz" | tr -d ' ')
half=$((size / 2))
head -c "$half" "$WORK/save.tar.gz" > "$WORK/save.1"
tail -c +$((half + 1)) "$WORK/save.tar.gz" > "$WORK/save.2"
expect "a first part is taken" "$(call -X PUT --data-binary "@$WORK/save.1" "$OWN/import/upload?upload=$UP&offset=0&length=$half&wait=true")" "\"received\":$half"
expect "a part out of turn says how much is there" "$(call -X PUT --data-binary "@$WORK/save.2" "$OWN/import/upload?upload=$UP&offset=$size" | field "(d.get('code'), d.get('received'))")" "('offset', $half)"
expect "another upload cannot begin over it" "$(call -X PUT --data-binary "@$WORK/save.1" "$OWN/import/upload?upload=e2e-upload-two&offset=0" | field "d['code']")" uploading
expect "nor is told of it" "$(call "$OWN/import/upload?upload=e2e-upload-two")" '"received":0'
expect "a part cut short is turned down" "$(call -o /dev/null -w '%{http_code}' -X PUT --data-binary "@$WORK/save.2" "$OWN/import/upload?upload=$UP&offset=$half&length=$((size * 2))")" 400
expect "and taken off again" "$(call "$OWN/import/upload?upload=$UP")" "\"received\":$half"
expect "the last part is taken" "$(call -X PUT --data-binary "@$WORK/save.2" "$OWN/import/upload?upload=$UP&offset=$half&length=$((size - half))")" "\"received\":$size"
expect "an import of less than was sent is turned down" "$(call -X PUT "$OWN/import?root=saves%2FMy%20World&world=true&from=upload&upload=$UP&size=$((size + 1))&wait=true" | field "d['code']")" invalid
expect "as is one of another upload" "$(call -X PUT "$OWN/import?root=saves%2FMy%20World&world=true&from=upload&upload=e2e-upload-two&size=$size&wait=true" | field "d['code']")" invalid
call -X PUT "$OWN/import?root=saves%2FMy%20World&world=true&from=upload&upload=$UP&size=$size&file=save.tar.gz&wait=true" >/dev/null
expect "a world of one's own is the server's" "$(call -o /dev/null -w '%{http_code}' "$OWN/files/content?path=/world/level.dat")" 200
expect "with its Nether where Paper keeps it" "$(call -o /dev/null -w '%{http_code}' "$OWN/files/content?path=/world_nether/DIM-1/region/r.0.0.mca")" 200
expect "and not locked" "$(call -o /dev/null -w '%{http_code}' "$OWN/files/content?path=/world/session.lock")" 404
# Saved to the organization's library from the server, a snapshot of it
# taken first: its world and its Nether, and nothing else, and the resource
# pack it was given. Downloaded, it is a zip of a single-player save. Given
# to a server of another kind, the Nether goes where that one keeps it, and
# the pack comes with it.
[ -n "${PACK_SHA:-}" ] || make_packs
expect "the server is given a resource pack" "$(call -X PUT --data-binary @"$WORK/pack.zip" "$OWN/resource-pack?name=e2e-pack.zip" | field "d['spec']['resourcePack']['sha1']")" "$PACK_SHA"
lib=$(call -d '{"name":"E2E island","server":"own-world"}' "$API/orgs/$ORG/worlds?wait=true")
LIB=$(echo "$lib" | field "d['id']") || fail "the world was not saved to the library: $lib"
expect "a world is saved to the library" "$(echo "$lib" | field "(d['ready'], d['root'], d['source'])")" "(True, 'world', 'server:own-world')"
expect "with a snapshot of the server taken first" "$(call "$OWN/snapshots" | field "[s['trigger'] for s in d['snapshots']]")" manual
expect "and with the server's resource pack" "$(echo "$lib" | field "(d['resourcePack']['sha1'], d['resourcePack']['uploaded']['name'])")" "('$PACK_SHA', 'e2e-pack.zip')"
call -o "$WORK/library.zip" "$API/orgs/$ORG/worlds/$LIB/archive"
expect "its download is a zip of its world, its Nether in it, and its pack" "$(python3 - "$WORK/library.zip" <<'PY'
import sys, zipfile
z = zipfile.ZipFile(sys.argv[1])
bad = z.testzip()
names = set(z.namelist())
print(bad, sorted({n.split("/")[0] for n in names}), "E2E island/level.dat" in names, "E2E island/DIM-1/region/r.0.0.mca" in names, "E2E island/resources.zip" in names)
PY
)" "None ['E2E island'] True True True"
call -d '{"name":"from-library","spec":{"eula":true,"loader":"vanilla","version":"1.21.4","state":"Stopped","resources":{"memory":"1Gi"},"storage":{"size":"1Gi"}}}' "$API/orgs/$ORG/servers" >/dev/null
call -X PUT "$API/orgs/$ORG/servers/from-library/import?world=true&library=$LIB&pack=true&wait=true" >/dev/null
expect "a world from the library is said to be from there" "$(call "$API/orgs/$ORG/servers/from-library" | field "(d['spec']['worldOrigin']['kind'], d['spec']['worldOrigin']['library']['id'] == '$LIB', d['spec']['worldOrigin']['library']['name'])")" "('library', True, 'E2E island')"
expect "a world from the library is a new server's" "$(call -o /dev/null -w '%{http_code}' "$API/orgs/$ORG/servers/from-library/files/content?path=/world/level.dat")" 200
expect "with its Nether where the game itself keeps it" "$(call -o /dev/null -w '%{http_code}' "$API/orgs/$ORG/servers/from-library/files/content?path=/world/DIM-1/region/r.0.0.mca")" 200
expect "and its resource pack" "$(call "$API/orgs/$ORG/servers/from-library" | field "(d['spec']['resourcePack']['sha1'], d['spec']['resourcePack']['uploaded']['name'])")" "('$PACK_SHA', 'e2e-pack.zip')"
expect "kept in the server's files" "$(call "$API/orgs/$ORG/servers/from-library/files/content?path=/.avsys/resource-pack-$PACK_SHA.zip" | python3 -c 'import hashlib,sys; print(hashlib.sha1(sys.stdin.buffer.read()).hexdigest())')" "$PACK_SHA"
call -X DELETE "$API/orgs/$ORG/servers/from-library?snapshot=false" >/dev/null
expect "a world is taken out of the library" "$(call -o /dev/null -w '%{http_code}' -X DELETE "$API/orgs/$ORG/worlds/$LIB")" 204
# A world uploaded to the library is kept unpacked, as its own files: a
# server made from it, and putting it back in that server, share them with
# it, and the server's snapshots add next to nothing of the world.
python3 - "$WORK/big.zip" <<'PY'
import os, sys, zipfile
with zipfile.ZipFile(sys.argv[1], "w", zipfile.ZIP_DEFLATED) as z:
    z.writestr("Big/level.dat", b"x")
    z.writestr("Big/region/r.0.0.mca", os.urandom(16 << 20))
    z.writestr("Big/region/r.0.1.mca", os.urandom(8 << 20))
    z.writestr("Big_nether/DIM-1/region/r.0.0.mca", os.urandom(2 << 20))
PY
BIGSIZE=$(((26 << 20) + 1))
big=$(call --data-binary "@$WORK/big.zip" "$API/orgs/$ORG/worlds/upload?name=E2E%20big&root=Big&file=big.zip")
BIG=$(echo "$big" | field "d['id']") || fail "the world was not uploaded to the library: $big"
expect "an uploaded world is kept unpacked, as large as it is" "$(echo "$big" | field "(d['ready'], d['kept'], d['root'], d['size'])")" "(True, 'folders', 'world', $BIGSIZE)"
FROMBIG=$API/orgs/$ORG/servers/from-big
call -d '{"name":"from-big","spec":{"eula":true,"loader":"paper","version":"1.21.4","state":"Stopped","resources":{"memory":"1Gi"},"storage":{"size":"1Gi"}}}' "$API/orgs/$ORG/servers" >/dev/null
call -X PUT "$FROMBIG/import?world=true&library=$BIG&wait=true" >/dev/null
expect "a server is made from it, its Nether where Paper keeps it" "$(call -o /dev/null -w '%{http_code}' "$FROMBIG/files/content?path=/world/region/r.0.1.mca") $(call -o /dev/null -w '%{http_code}' "$FROMBIG/files/content?path=/world_nether/DIM-1/region/r.0.0.mca") $(call -o /dev/null -w '%{http_code}' "$FROMBIG/files/content?path=/world/level.dat")" "200 200 200"
expect "and says it is from there" "$(call "$FROMBIG" | field "(d['spec']['worldOrigin']['kind'], d['spec']['worldOrigin']['library']['id'] == '$BIG')")" "('library', True)"
added=$(call -X POST "$FROMBIG/snapshots?wait=true" | field "d['added']")
echo "the server's first snapshot added $added bytes; the world is $BIGSIZE"
[ "$added" -lt $((BIGSIZE / 10)) ] || fail "the server's first snapshot added $added bytes of a world of $BIGSIZE it shares with the library"
echo "ok: its first snapshot adds next to nothing of the world"
echo "changed" | call -X PUT --data-binary @- "$FROMBIG/files/content?path=/world/region/r.0.1.mca" >/dev/null
call -X PUT "$FROMBIG/import?world=true&replace=true&library=$BIG&wait=true" >/dev/null
expect "put back, it is the library's again" "$(call "$FROMBIG/files/content?path=/world/region/r.0.1.mca" | wc -c | tr -d ' ')" $((8 << 20))
added=$(call "$FROMBIG/snapshots" | field "[s['added'] for s in d['snapshots'] if s['trigger'] == 'pre-replace'][0]")
echo "the snapshot taken before it was put back added $added bytes"
[ "$added" -lt $((BIGSIZE / 10)) ] || fail "the snapshot before putting the world back added $added bytes"
echo "ok: and so does the one before it was put back"
ids=$(call "$FROMBIG/snapshots" | field "__import__('json').dumps([s['id'] for s in d['snapshots']])")
call -X DELETE -d "{\"ids\":$ids}" "$API/orgs/$ORG/snapshots" >/dev/null
call -X DELETE "$FROMBIG?snapshot=false" >/dev/null
# A world kept as the library kept them before, as its archive, is kept as
# its own files once the panel starts again, under the same ID. That needs
# restic in the panel, and the panel restarted.
if [ -n "${AVSYS_E2E_PANEL_EXEC:-}" ] && [ -n "${AVSYS_E2E_PANEL_RESTART:-}" ]; then
  # Lists are read without a lock on the repository, as the panel reads
  # them: one held here would get in the way of the panel's forget and
  # prune. What is written waits for the panel's lock, as the panel waits
  # for anyone else's.
  panel_restic() {
    # shellcheck disable=SC2086 # a command and its arguments
    $AVSYS_E2E_PANEL_EXEC /usr/local/bin/restic --repo "/backups/$ORG" --password-file "/backups/$ORG.key" --no-cache --retry-lock 1m "$@"
  }
  python3 - "$WORK/old.zip" <<'PY'
import os, sys, zipfile
with zipfile.ZipFile(sys.argv[1], "w", zipfile.ZIP_DEFLATED) as z:
    z.writestr("world/level.dat", b"x")
    z.writestr("world/region/r.0.0.mca", os.urandom(4 << 20))
PY
  old=$(call --data-binary "@$WORK/old.zip" "$API/orgs/$ORG/worlds/upload?name=E2E%20old&root=world&file=old.zip")
  OLD=$(echo "$old" | field "d['id']") || fail "the world was not uploaded to the library: $old"
  unpacked=$(panel_restic snapshots --no-lock --json --host "world-$OLD" | field "d[0]['id']") || fail "the panel's restic could not be run"
  panel_restic backup --stdin --stdin-filename world.archive --host "world-$OLD" --tag avsys --tag trigger=template --tag by=e2e < "$WORK/old.zip" >/dev/null
  panel_restic forget "$unpacked" >/dev/null
  sh -c "$AVSYS_E2E_PANEL_RESTART" >/dev/null || fail "the panel did not come back"
  for _ in $(seq 1 90); do curl -fsS -o /dev/null "$API/meta" 2>/dev/null && break; sleep 2; done
  for _ in $(seq 1 90); do [ "$(call "$API/orgs/$ORG/worlds/$OLD" 2>/dev/null | field "(d.get('kept'), d.get('ready'))" 2>/dev/null)" = "('folders', True)" ] && break; sleep 2; done
  expect "a world kept as an archive is kept unpacked once the panel starts, under the same ID" "$(call "$API/orgs/$ORG/worlds/$OLD" | field "(d['id'] == '$OLD', d['ready'], d['kept'], d['root'], d['size'], d.get('unpackError'))")" "(True, True, 'folders', 'world', $(((4 << 20) + 1)), None)"
  # The archive goes once the world is no longer held, as the panel prunes
  # it.
  kept_as() { panel_restic snapshots --no-lock --json --host "world-$OLD" | field "[('form=folders' in s['tags'], 'world.archive' in str(s['paths'])) for s in d]"; }
  for _ in $(seq 1 60); do [ "$(kept_as 2>/dev/null)" = "[(True, False)]" ] && break; sleep 2; done
  expect "and its archive is gone" "$(kept_as)" "[(True, False)]"
  call -o "$WORK/old-download.zip" "$API/orgs/$ORG/worlds/$OLD/archive"
  expect "it is downloaded as a save" "$(python3 -c 'import sys, zipfile; z = zipfile.ZipFile(sys.argv[1]); print(sorted(n for n in z.namelist() if not n.endswith("/")))' "$WORK/old-download.zip")" "['E2E old/level.dat', 'E2E old/region/r.0.0.mca']"
  call -X DELETE "$API/orgs/$ORG/worlds/$OLD" >/dev/null
else
  echo "skipped: a world kept as an archive kept unpacked as the panel starts (AVSYS_E2E_PANEL_EXEC and AVSYS_E2E_PANEL_RESTART are not set)"
fi
call -X DELETE "$API/orgs/$ORG/worlds/$BIG" >/dev/null
# Its world replaced by another: a snapshot is taken first, only the world's
# folders are replaced, and the snapshot puts the old one back.
echo "kept" | call -X PUT --data-binary @- "$OWN/files/content?path=/kept.txt" >/dev/null
expect "only a world replaces a world" "$(call -X PUT --data-binary "@$WORK/other.tar.gz" "$OWN/import?root=Other&replace=true" | field "d['code']")" invalid
# Answered once the archive is in; the panel sees the rest through.
expect "a world sent to replace another is answered once it is in" "$(call -o /dev/null -w '%{http_code}' -X PUT --data-binary "@$WORK/other.tar.gz" "$OWN/import?root=Other&world=true&replace=true")" 202
for _ in $(seq 1 120); do [ "$(call "$OWN/operation")" = null ] && break; sleep 1; done
expect "and then replaced" "$(call "$OWN/operation")" null
expect "a world is replaced" "$(call -o /dev/null -w '%{http_code}' "$OWN/files/content?path=/world/region/r.1.1.mca") $(call -o /dev/null -w '%{http_code}' "$OWN/files/content?path=/world/region/r.0.0.mca") $(call -o /dev/null -w '%{http_code}' "$OWN/files/content?path=/world_nether/DIM-1/region/r.0.0.mca")" "200 404 404"
expect "and the server's other files are kept" "$(call "$OWN/files/content?path=/kept.txt")" kept
expect "and the server can start" "$(call "$OWN" | field "d['status'].get('message', '')")" ""
expect "the world put in its place is said to be uploaded" "$(call "$OWN" | field "d['spec']['worldOrigin']['kind']")" upload
before=$(call "$OWN/snapshots" | field "[s['id'] for s in d['snapshots'] if s['trigger'] == 'pre-replace'][0]") || fail "no snapshot was taken before the world was replaced"
call -X POST "$OWN/snapshots/$before/restore?wait=true" >/dev/null
expect "the snapshot before it puts the old world back" "$(call -o /dev/null -w '%{http_code}' "$OWN/files/content?path=/world/region/r.0.0.mca") $(call -o /dev/null -w '%{http_code}' "$OWN/files/content?path=/world/region/r.1.1.mca")" "200 404"
expect "and where it came from" "$(call "$OWN" | field "(d['spec']['worldOrigin']['kind'], d['spec']['worldOrigin']['file'])")" "('upload', 'save.tar.gz')"
# Or by a new one, which the game makes as the server next starts, with the
# settings asked for.
expect "a new world takes the place of another" "$(call -o /dev/null -w '%{http_code}' -X PUT -d '{"properties":{"level-seed":"42"}}' "$OWN/import?world=new&replace=true")" 202
for _ in $(seq 1 120); do [ "$(call "$OWN/operation")" = null ] && break; sleep 1; done
expect "its world is gone, for the game to make" "$(call -o /dev/null -w '%{http_code}' "$OWN/files/content?path=/world/level.dat") $(call -o /dev/null -w '%{http_code}' "$OWN/files/content?path=/world_nether/DIM-1/region/r.0.0.mca")" "404 404"
expect "the rest is kept" "$(call "$OWN/files/content?path=/kept.txt")" kept
expect "and the new one is made with the seed asked for" "$(call "$OWN" | field "d['spec']['properties'].get('level-seed')")" 42
expect "which it says" "$(call "$OWN" | field "(d['spec']['worldOrigin']['kind'], d['spec']['worldOrigin']['seed'])")" "('new', '42')"
expect "with a snapshot of the old one taken first" "$(call "$OWN/snapshots" | field "len([s for s in d['snapshots'] if s['trigger'] == 'pre-replace'])")" 2
ids=$(call "$OWN/snapshots" | field "__import__('json').dumps([s['id'] for s in d['snapshots']])")
call -X DELETE -d "{\"ids\":$ids}" "$API/orgs/$ORG/snapshots" >/dev/null
call -X DELETE "$OWN?snapshot=false" >/dev/null

fi

if part history; then

step "extra ports"
# A port a mod listens on beside the game is opened to players: here a web
# server in the workspace, which shares the game's pod, stands in for one.
ported=$(call -X PATCH -d '{"spec":{"ports":[{"name":"web","port":8100,"protocol":"TCP"}]}}' "$SRV")
expect "a server is given an extra port" "$(echo "$ported" | field "d['spec']['ports']")" "'name': 'web'"
for _ in $(seq 1 60); do
  PUBLIC=$(call "$SRV" | field "next((p.get('publicPort', 0) for p in d['status'].get('ports', [])), 0)")
  [ "$PUBLIC" != 0 ] && break
  sleep 2
done
[ "$PUBLIC" != 0 ] || fail "the extra port was not opened: $(call "$SRV" | field "d['status'].get('ports')")"
echo "ok: it is opened on public port $PUBLIC"
if [ -n "${AVSYS_E2E_PORT_RANGE:-}" ]; then
  first=${AVSYS_E2E_PORT_RANGE%-*}; last=${AVSYS_E2E_PORT_RANGE#*-}
  expect "from the range the install gives out" "$([ "$PUBLIC" -ge "$first" ] && [ "$PUBLIC" -le "$last" ] && echo yes)" yes
  expect "and players are told where" "$(call "$SRV" | field "d['status']['ports'][0].get('address', '')")" ":$PUBLIC"
fi
expect "the game's own port cannot be one" "$(call -X PATCH -d '{"spec":{"ports":[{"name":"game","port":25565}]}}' "$SRV" | field "d['message']")" "the game's own"
if [ -n "${AVSYS_E2E_NODE_IP:-}" ]; then
  # Served for as long as a session of its own lasts, which is ended once
  # it has been reached, or after two minutes.
  ssh -n -i "$WORK/key" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -p "$SSH_PORT" "probe.$ORG@$ssh_host" \
    'echo reached through its port > /tmp/port.txt; cd /tmp && exec timeout 120 python3 -m http.server 8100' >/dev/null 2>&1 &
  serving=$!
  reached=""
  for _ in $(seq 1 30); do
    # From where the install's players would be: beside the node, or on it
    # when nothing else can reach its address.
    reached=$(${AVSYS_E2E_ON_NODE:-} wget -q -T 3 -O - "http://$AVSYS_E2E_NODE_IP:$PUBLIC/port.txt" 2>/dev/null) && break
    sleep 2
  done
  expect "something listening on it is reached from outside" "$reached" "reached through its port"
  kill "$serving" 2>/dev/null || true
else
  echo "skip: reaching an extra port needs a node's address"
fi
expect "and the port is closed again" "$(call -X PATCH -d '{"spec":{"ports":[]}}' "$SRV" | field "d['spec'].get('ports') or []")" "[]"

step "a mod's port"
# A mod that listens on a port of its own has it opened as it is added, and
# set in its config as the game starts, with where players reach it.
mods=$(call "$SRV" | field "__import__('json').dumps(d['spec']['mods'])")
with=$(python3 -c 'import json, sys; m = json.loads(sys.argv[1]); m.append({"source": "modrinth", "kind": "plugin", "project": "simple-voice-chat"}); print(json.dumps({"spec": {"mods": m}}))' "$mods")
added=$(call -X PATCH -d "$with" "$SRV")
expect "Simple Voice Chat added opens its port" "$(echo "$added" | field "[(p['name'], p['port'], p['protocol'], p.get('for')) for p in d['spec'].get('ports', [])]")" "[('voice-chat', 24454, 'UDP', 'simple-voice-chat')]"
VOICE=0
for _ in $(seq 1 60); do
  VOICE=$(call "$SRV" | field "next((p['address'] for p in d['status'].get('ports', []) if p['name'] == 'voice-chat' and p.get('address')), 0)")
  [ "$VOICE" != 0 ] && break
  sleep 2
done
[ "$VOICE" != 0 ] || fail "its port was not opened: $(call "$SRV" | field "d['status'].get('ports')")"
echo "ok: it is reached at $VOICE"
call -X POST "$SRV/restart" >/dev/null
for _ in $(seq 1 90); do
  [ "$(phase_now)" != Running ] && break
  sleep 1
done
wait_phase Running
voice=$(call -f "$SRV/files/content?path=/plugins/voicechat/voicechat-server.properties") || fail "its config could not be read"
expect "it listens on that port" "$voice" "
port=24454
"
expect "and tells players where it is reached" "$voice" "
voice_host=$VOICE
"
expect "its voice server started" "$(call -f "$SRV/files/content?path=/logs/latest.log")" "Voice chat server started at port 24454"
game_clean "and the game's log is clean"
expect "taken off, its port is closed" "$(call -X PATCH -d "{\"spec\":{\"mods\":$mods}}" "$SRV" | field "d['spec'].get('ports') or []")" "[]"
step "a sleeping server's Bedrock port"
# While a server sleeps, the panel answers on its extra ports in the game's
# place. Bedrock players, through Geyser, see it in their server list as
# asleep, which does not wake it; joining does. Once its game runs, its
# ports reach the game's pod again: a web server in the workspace stands in
# for a map.
if [ -n "${AVSYS_E2E_NODE_IP:-}" ]; then
  set_spec '{"spec":{"ports":[{"name":"geyser","port":19132,"protocol":"UDP"},{"name":"map","port":8100,"protocol":"TCP"}],"sleep":{"enabled":true,"idleMinutes":1}}}'
  GEYSER=$(public_port geyser)
  MAP=$(public_port map)
  wait_phase Sleeping
  echo "ok: idle for a minute, it sleeps"
  expect "Bedrock's server list is told it is asleep" "$(portping bedrock "$GEYSER")" "MCPE;Asleep. Join to wake it up.;"
  stays Sleeping 5
  echo "ok: and that does not wake it"
  probe_port join "$GEYSER" >/dev/null
  wait_until Starting
  echo "ok: a Bedrock player joining wakes it"
  set_spec '{"spec":{"sleep":{"enabled":false}}}'
  expect "and the list is told it is starting" "$(portping bedrock "$GEYSER")" "MCPE;Starting up. Try again in a moment.;"
  wait_phase Running
  ssh -n -i "$WORK/key" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -p "$SSH_PORT" "probe.$ORG@$ssh_host" \
    'echo reached its pod > /tmp/port.txt; cd /tmp && exec timeout 120 python3 -m http.server 8100' >/dev/null 2>&1 &
  serving=$!
  reached=""
  for _ in $(seq 1 30); do
    reached=$(${AVSYS_E2E_ON_NODE:-} wget -q -T 3 -O - "http://$AVSYS_E2E_NODE_IP:$MAP/port.txt" 2>/dev/null) && break
    sleep 2
  done
  kill "$serving" 2>/dev/null || true
  expect "running, its ports reach its pod again" "$reached" "reached its pod"
  set_spec '{"spec":{"ports":[]}}'
else
  echo "skip: reaching an extra port needs a node's address"
fi

step "router"
expect "status is proxied by hostname" "$(python3 "$HERE/mcping.py" "$HOST" status "$ROUTER_HOST" "$ROUTER_PORT")" "e2e probe"
expect "unknown hostnames are answered" "$(python3 "$HERE/mcping.py" "nope.$ORG.test" status "$ROUTER_HOST" "$ROUTER_PORT")" "Unknown server"

fi

if part servers; then

step "invites"
# Someone new joins with an invite link, as the invite page does it: with a
# cookie, not a token. The panel cannot delete accounts, so theirs is left
# behind, in no organization once they leave.
INVITE=$(call -d '{"role":"viewer","maxUses":1,"expiresInHours":1}' "$API/orgs/$ORG/invites" | field "d['token']") || fail "no invite was made"
expect "an invite says what it is for to whoever has the link" "$(curl -sS "$API/invites/$INVITE" | field "(d['org']['slug'], d['role'], d['usable'])")" "('$ORG', 'viewer', True)"
GUEST=guest-$(date +%s)
guest() { curl -sS -b "$WORK/guest.jar" -c "$WORK/guest.jar" -H 'X-Avsys: 1' "$@"; }
expect "someone new makes an account with it" "$(guest -o /dev/null -w '%{http_code}' -d "{\"username\":\"$GUEST\",\"password\":\"e2e guest password\",\"invite\":\"$INVITE\"}" "$API/auth/register")" 201
expect "and is a member, with the role it gave" "$(call "$API/orgs/$ORG/members" | field "[m['role'] for m in d if m['username'] == '$GUEST']")" "['viewer']"
expect "in that organization only, and not an administrator" "$(guest "$API/me" | field "(d['user']['isAdmin'], [o['slug'] for o in d['orgs']])")" "(False, ['$ORG'])"
expect "they see its servers" "$(guest -o /dev/null -w '%{http_code}' "$SRV")" 200
expect "but as a viewer cannot stop one" "$(guest -o /dev/null -w '%{http_code}' -X POST "$SRV/stop")" 403
expect "the invite was for one person" "$(call "$API/orgs/$ORG/invites" | field "[(i['uses'], i['maxUses']) for i in d if i['token'] == '$INVITE']")" "[(1, 1)]"
expect "and its link says so" "$(curl -sS "$API/invites/$INVITE" | field "d['usable']")" False
expect "the next to follow it is told so, and no account is made" "$(curl -sS -H 'X-Avsys: 1' -d "{\"username\":\"$GUEST-2\",\"password\":\"e2e guest password\",\"invite\":\"$INVITE\"}" "$API/auth/register" | field "d['code']")" invite_unusable
expect "nor can they sign in" "$(curl -sS -o /dev/null -w '%{http_code}' -H 'X-Avsys: 1' -d "{\"username\":\"$GUEST-2\",\"password\":\"e2e guest password\"}" "$API/auth/login")" 401
GUEST_ID=$(guest "$API/me" | field "d['user']['id']")
expect "a member can leave" "$(guest -o /dev/null -w '%{http_code}' -X DELETE "$API/orgs/$ORG/members/$GUEST_ID")" 204
expect "and then sees nothing of it" "$(guest -o /dev/null -w '%{http_code}' "$SRV")" 404
expect "an invite can be revoked" "$(call -o /dev/null -w '%{http_code}' -X DELETE "$API/orgs/$ORG/invites/$INVITE")" 204
expect "and its link is then gone" "$(curl -sS -o /dev/null -w '%{http_code}' "$API/invites/$INVITE")" 404
guest -o /dev/null -X POST "$API/auth/logout"
expect "their session ends on signing out" "$(guest -o /dev/null -w '%{http_code}' "$API/me")" 401

step "nodes"
# Measuring every node's speed goes on while the rest of this step runs.
expect "the nodes' speed is measured from the panel" "$(call -o /dev/null -w '%{http_code}' -X POST "$API/nodes/measure")" 202
expect "one measuring at a time" "$(call -X POST "$API/nodes/measure" | field "d['code']")" busy
# The node the panel would choose, which is a ready one with room.
NODE=$(call "$API/nodes?memory=1Gi" | field "d['automatic']") || fail "no node would be chosen"
expect "the cluster's nodes are listed, with where a server would go" "$(call "$API/nodes?memory=1Gi" | field "[(n['ready'], n['free'] > 0) for n in d['nodes'] if n['name'] == d['automatic']]")" "[(True, True)]"
expect "a node that is not there cannot be chosen" "$(call -o /dev/null -w '%{http_code}' -d '{"name":"placed","node":"no-such-node","spec":{"eula":true,"loader":"vanilla","version":"1.21.4","state":"Stopped"}}' "$API/orgs/$ORG/servers")" 400
call -d "{\"name\":\"placed\",\"node\":\"$NODE\",\"spec\":{\"eula\":true,\"loader\":\"vanilla\",\"version\":\"1.21.4\",\"state\":\"Stopped\",\"resources\":{\"memory\":\"1Gi\"},\"storage\":{\"size\":\"1Gi\"}}}" "$API/orgs/$ORG/servers" >/dev/null
for _ in $(seq 1 60); do
  [ "$(call "$API/orgs/$ORG/servers/placed" | field "d['status'].get('node', '')")" = "$NODE" ] && break
  sleep 1
done
expect "a server put on a node runs there" "$(call "$API/orgs/$ORG/servers/placed" | field "d['status'].get('node')")" "$NODE"
# With another node, the server is moved there, its files with it.
OTHER_NODE=$(call "$API/nodes?memory=1Gi" | field "next((n['name'] for n in d['nodes'] if n['ready'] and n['name'] != '$NODE'), '')")
if [ -n "$OTHER_NODE" ]; then
  PLACED="$API/orgs/$ORG/servers/placed"
  for _ in $(seq 1 90); do
    echo "moved with it" | call -f -X PUT --data-binary @- "$PLACED/files/content?path=/moved.txt" >/dev/null 2>&1 && break
    sleep 2
  done
  # Its workspace home too, where people keep what they install, which an
  # ordinary snapshot leaves out.
  echo "home moved with it" | call -X PUT --data-binary @- "$PLACED/files/content?path=/.workspace/moved-home.txt" >/dev/null
  placement=$(call "$PLACED/placement")
  expect "its files are on its node's own disk" "$(echo "$placement" | field "(d.get('node'), d.get('local'))" 2>/dev/null) $placement" "('$NODE', True)"
  moved=$(call -X POST -d "{\"node\":\"$OTHER_NODE\"}" "$PLACED/move?wait=true")
  case "$moved" in *'"code"'*) fail "moving the server: $moved" ;; esac
  expect "a server is moved to another node" "$(call "$PLACED" | field "d['status'].get('node')")" "$OTHER_NODE"
  expect "with its files" "$(call "$PLACED/files/content?path=/moved.txt")" "moved with it"
  expect "and its workspace home" "$(call "$PLACED/files/content?path=/.workspace/moved-home.txt")" "home moved with it"
  expect "and is as it was, stopped" "$(call "$PLACED" | field "(d['spec']['state'], d['status']['phase'])")" "('Stopped', 'Stopped')"
  expect "the snapshot that carried them is kept" "$(call "$PLACED/snapshots" | field "[s['trigger'] for s in d['snapshots']]")" "'move'"
  expect "and it cannot be moved to where it is" "$(call -X POST -d "{\"node\":\"$OTHER_NODE\"}" "$PLACED/move" | field "d['message']")" "on $OTHER_NODE already"
  # Its node is cordoned, as before maintenance: the server is moved off it,
  # its files read where they are, and none is moved to it. Cordoning is
  # done on the cluster, through AVSYS_E2E_ON_NODE.
  if [ -n "${AVSYS_E2E_ON_NODE:-}" ]; then
    echo "written on a cordoned node" | call -X PUT --data-binary @- "$PLACED/files/content?path=/cordoned.txt" >/dev/null
    CORDONED=$OTHER_NODE
    sh -c "$AVSYS_E2E_ON_NODE kubectl cordon $CORDONED" >/dev/null
    expect "a cordoned node says so" "$(call "$API/nodes" | field "[(n['ready'], n.get('cordoned', False)) for n in d['nodes'] if n['name'] == '$CORDONED']")" "[(False, True)]"
    moved=$(call -X POST -d "{\"node\":\"$NODE\"}" "$PLACED/move?wait=true")
    case "$moved" in *'"code"'*) fail "moving the server off a cordoned node: $moved" ;; esac
    expect "a server is moved off a cordoned node" "$(call "$PLACED" | field "d['status'].get('node')")" "$NODE"
    expect "with its files" "$(call "$PLACED/files/content?path=/cordoned.txt") $(call "$PLACED/files/content?path=/moved.txt")" "written on a cordoned node moved with it"
    expect "and is as it was, stopped" "$(call "$PLACED" | field "(d['spec']['state'], d['status']['phase'])")" "('Stopped', 'Stopped')"
    expect "a server is not moved to a cordoned node" "$(call -X POST -d "{\"node\":\"$CORDONED\"}" "$PLACED/move" | field "d['message']")" "$CORDONED is cordoned"
    sh -c "$AVSYS_E2E_ON_NODE kubectl uncordon $CORDONED" >/dev/null
    CORDONED=
  else
    echo "skip: cordoning a node needs AVSYS_E2E_ON_NODE"
  fi
  # Its snapshot is let go of, so that the organization's are the probe's.
  ids=$(call "$PLACED/snapshots" | field "__import__('json').dumps([s['id'] for s in d['snapshots']])")
  call -X DELETE -d "{\"ids\":$ids}" "$API/orgs/$ORG/snapshots" >/dev/null
else
  echo "skip: moving a server needs a second node"
fi
call -X DELETE "$API/orgs/$ORG/servers/placed?snapshot=false" >/dev/null
# A node is kept out of automatic placement, and let back in.
expect "a node can be kept from taking new servers" "$(call -o /dev/null -w '%{http_code}' -X PATCH -d '{"automatic":false}' "$API/nodes/$NODE")" 204
expect "and says so" "$(call "$API/nodes" | field "[n['automatic'] for n in d['nodes'] if n['name'] == '$NODE']")" "[False]"
call -X PATCH -d '{"automatic":true}' "$API/nodes/$NODE" >/dev/null
expect "and let take them again" "$(call "$API/nodes" | field "[n['automatic'] for n in d['nodes'] if n['name'] == '$NODE']")" "[True]"
# As long as the panel lets a measuring take, and a little more.
for _ in $(seq 1 220); do
  [ "$(call "$API/nodes" | field "d['measuring']")" = False ] && break
  sleep 3
done
measured=$(call "$API/nodes")
expect "every node that is up is measured" "$(echo "$measured" | field "(d['measuring'], d.get('measured', {}).get('failed', []), d.get('measured', {}).get('error', ''))")" "(False, [], '')"
expect "and has a speed" "$(echo "$measured" | field "all(n['score'] > 0 for n in d['nodes'] if n['ready'])")" True

fi

if part history; then

step "domains"
# The organization claims its domain; another cannot use a name under it.
expect "an organization is given its domain" "$(call -X PUT -d "{\"domains\":[\"$ORG.test\"]}" "$API/orgs/$ORG/domains" | field "d['domains']")" "['$ORG.test']"
OTHER=$ORG-other
call -d "{\"name\":\"Other $ORG\",\"slug\":\"$OTHER\"}" "$API/orgs" >/dev/null
expect "another organization's server cannot take a name under it" "$(call -d "{\"name\":\"squat\",\"spec\":{\"eula\":true,\"loader\":\"vanilla\",\"version\":\"1.21.4\",\"state\":\"Stopped\",\"expose\":{\"hostname\":\"squat.$ORG.test\"}}}" "$API/orgs/$OTHER/servers" | field "d['code']")" domain_claimed
expect "nor claim one overlapping it" "$(call -X PUT -d "{\"domains\":[\"x.$ORG.test\"]}" "$API/orgs/$OTHER/domains" | field "d['code']")" domain_claimed
expect "and its own server keeps its name" "$(call -X PATCH -d '{"spec":{"displayName":"Probe"}}' "$SRV" | field "d['spec']['expose']['hostname']")" "$HOST"
call -X DELETE "$API/orgs/$OTHER" >/dev/null

step "stop keeps the workspace"
call -X POST "$SRV/stop" >/dev/null
wait_phase Stopped
expect "files reachable while stopped" "$(call "$SRV/files/content?path=/e2e.txt")" "written by e2e"
expect "router says offline" "$(python3 "$HERE/mcping.py" "$HOST" status "$ROUTER_HOST" "$ROUTER_PORT")" "Offline"
# Listed as a server the game will not let anyone into, not as an empty one.
expect "and lists it as closed" "$(python3 "$HERE/mcping.py" "$HOST" status "$ROUTER_HOST" "$ROUTER_PORT" | field "(d['version']['name'], d['version']['protocol'] < 0)")" "('Offline', True)"
# Its own icon is in the list while the game is not running to send it.
python3 -c '
import struct, sys, zlib
w = h = 64
rows = b"".join(b"\x00" + bytes((40, 180, 140)) * w for _ in range(h))
chunk = lambda t, d: struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d) & 0xffffffff)
sys.stdout.buffer.write(b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0)) + chunk(b"IDAT", zlib.compress(rows)) + chunk(b"IEND", b""))' > "$WORK/icon.png"
expect "a server is given an icon" "$(call -o /dev/null -w '%{http_code}' -X PUT --data-binary "@$WORK/icon.png" "$SRV/icon")" 204
expect "which is written where the game looks for it" "$(call "$SRV/files/content?path=/server-icon.png" | python3 -c 'import struct, sys; d = sys.stdin.buffer.read(); print(d[1:4].decode(), struct.unpack(">II", d[16:24]))')" "PNG (64, 64)"
shown=$(call "$SRV/icon" | python3 -c 'import hashlib, sys; print(hashlib.sha1(sys.stdin.buffer.read()).hexdigest())')
expect "and shown in the server list though the server is off" "$(python3 "$HERE/mcping.py" "$HOST" status "$ROUTER_HOST" "$ROUTER_PORT" | field "d.get('icon')")" "$shown"
# A ~/.bashrc of someone's own is read by their commands, never the panel's.
echo 'echo read >> ~/bashrc-read' | call -X PUT --data-binary @- "$SRV/files/content?path=/.workspace/.bashrc" >/dev/null
stopped=$(call -X POST "$SRV/snapshots?wait=true")
LAST=$(echo "$stopped" | field "d['id']") || fail "no snapshot was taken of the stopped server: $stopped"
expect "a stopped server is snapshotted" "$(echo "$stopped" | field "d['trigger']")" manual
expect "the panel's own commands do not read anyone's ~/.bashrc" "$(call -o /dev/null -w '%{http_code}' "$SRV/files/content?path=/.workspace/bashrc-read")" 404
ssh -n -i "$WORK/key" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR \
  -p "$SSH_PORT" "probe.$ORG@$ssh_host" true >/dev/null 2>&1 || true
expect "a person's commands over ssh do" "$(call "$SRV/files/content?path=/.workspace/bashrc-read")" read
ssh -n -i "$WORK/key" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR \
  -p "$SSH_PORT" "probe.$ORG@$ssh_host" 'rm -f ~/.bashrc ~/bashrc-read' >/dev/null 2>&1 || true

step "scheduled snapshots"
RUN="$POLICY/run?wait=true"
outcome="[(r['server'], r['outcome'], r.get('removed', 0)) for r in d['results']]"
expect "a server nothing has happened to gets no new snapshot" "$(call -X POST "$RUN" | field "$outcome")" "[('probe', 'unchanged', 0)]"
expect "but is marked as having had its run" "$(call "$SRV" | field "'lastRun' in d['status']['snapshots']")" True
echo "something happened" | call -X PUT --data-binary @- "$SRV/files/content?path=/scheduled.txt" >/dev/null
expect "one that has changed gets one" "$(call -X POST "$RUN" | field "$outcome")" "[('probe', 'snapshot', 0)]"
# Keep a single day's worth, and take another the same day: the older one goes.
call -X PUT -d '{"enabled":false,"minute":540,"keep":{"daily":1}}' "$POLICY" >/dev/null
echo "and again" | call -X PUT --data-binary @- "$SRV/files/content?path=/scheduled.txt" >/dev/null
expect "what the policy no longer keeps is removed" "$(call -X POST "$RUN" | field "$outcome")" "[('probe', 'snapshot', 1)]"
expect "and only scheduled snapshots are" "$(call "$SRV/snapshots" | field "sorted(s['trigger'] for s in d['snapshots'])")" "['manual', 'manual', 'pre-replace', 'pre-restore', 'scheduled']"
# A server can leave its organization's schedule, and come back to it.
expect "a server can switch its own off" "$(call -X PATCH -d '{"spec":{"backups":{"enabled":false}}}' "$SRV" | field "d['spec']['backups']")" "{'enabled': False}"
expect "a run passes over it" "$(call -X POST "$RUN" | field "$outcome")" "[('probe', 'skipped', 0)]"
expect "and it can follow the organization again" "$(call -X PATCH -d '{"spec":{"backups":null}}' "$SRV" | field "'backups' in d['spec']")" False
expect "changing its schedule did not count as the server changing" "$(call -X POST "$RUN" | field "$outcome")" "[('probe', 'unchanged', 0)]"

step "offsite copy"
OFFSITE=$API/orgs/$ORG/offsite
if [ "$(call "$OFFSITE" | field "d['configured']")" = True ]; then
  # The panel also copies on its own, a little after snapshots change, so a
  # copy asked for here may find one going, or find its work already done.
  # What is checked is where things stand afterwards.
  copy_offsite() {
    for _ in $(seq 1 60); do
      out=$(call -X POST "$OFFSITE/run?wait=true")
      case "$out" in *'"busy"'*) sleep 2 ;; *) echo "$out"; return ;; esac
    done
  }
  here() { call "$API/orgs/$ORG/snapshots" | field "len(d['snapshots'])"; }
  there() { call "$OFFSITE/snapshots" | field "len(d['snapshots'])"; }
  copy_offsite >/dev/null
  expect "every snapshot is copied offsite" "$(there)" "$(here)"
  expect "and nothing is left waiting" "$(call "$OFFSITE" | field "(d['pending'], 'error' in d)")" "(False, False)"
  extra=$(call -X POST "$SRV/snapshots?wait=true" | field "d['id']") || fail "no snapshot was taken for the offsite check"
  expect "a new one is waiting to be copied" "$(call "$OFFSITE" | field "d['pending']")" True
  copy_offsite >/dev/null
  expect "and is then there too" "$(there)" "$(here)"
  expect "a snapshot can be deleted" "$(call -o /dev/null -w '%{http_code}' -X DELETE "$API/orgs/$ORG/snapshots/$extra?wait=true")" 204
  # Deleted, it waits in Recently deleted, where it can still be put back:
  # the offsite copy keeps it until it is removed for good here.
  expect "it waits in Recently deleted" "$(call "$API/orgs/$ORG/bin" | field "'$extra' in [s['id'] for s in d['snapshots']]")" True
  copy_offsite >/dev/null
  expect "and is kept there meanwhile" "$(there)" "$(( $(here) + 1 ))"
  expect "it can be removed for good at once by the panel's administrator" "$(call -X DELETE "$API/orgs/$ORG/bin/$extra" | field "d['removed']")" 1
  copy_offsite >/dev/null
  expect "one removed for good here is removed there" "$(there)" "$(here)"
  expect "snapshots are only brought back into an organization that has none" "$(call -X POST "$OFFSITE/fetch" | field "d['code']")" has_snapshots
else
  echo "skipped: this panel copies snapshots nowhere else"
fi

step "a new server from a snapshot"
COPY=$API/orgs/$ORG/servers/copy
expect "a snapshot says what its server was" "$(call "$API/orgs/$ORG/snapshots/$LAST" | field "(d['server'], d['spec']['version'], d['spec']['loader'])")" "('probe', '1.21.4', 'paper')"
expect "its modpack is not chosen again" "$(call -o /dev/null -w '%{http_code}' -d "{\"name\":\"copy\",\"fromSnapshot\":\"$LAST\",\"spec\":{\"modpack\":{\"source\":\"modrinth\",\"project\":\"fabulously-optimized\"}}}" "$API/orgs/$ORG/servers")" 400
expect "nor is it put on a version its software has no build for" "$(call -o /dev/null -w '%{http_code}' -d "{\"name\":\"copy\",\"fromSnapshot\":\"$LAST\",\"spec\":{\"version\":\"1.2.3\"}}" "$API/orgs/$ORG/servers")" 400
# Answers once the files are in. It is then started, being asked for nothing
# else, and given one of the original's two plugins.
# And a picture of its own, in place of the one its files bring.
own=$(python3 -c '
import base64, struct, zlib
w = h = 64
rows = b"".join(b"\x00" + bytes((200, 60, 60)) * w for _ in range(h))
chunk = lambda t, d: struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d) & 0xffffffff)
print(base64.b64encode(b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0)) + chunk(b"IDAT", zlib.compress(rows)) + chunk(b"IEND", b"")).decode())')
copied=$(call -d "{\"name\":\"copy\",\"fromSnapshot\":\"$LAST\",\"picture\":\"$own\",\"spec\":{\"expose\":{\"hostname\":\"copy.$ORG.test\"},\"mods\":[{\"source\":\"modrinth\",\"kind\":\"plugin\",\"project\":\"luckperms\"}]}}" "$API/orgs/$ORG/servers?wait=true")
case "$copied" in *'"spec"'*) ;; *) fail "no server was made from the snapshot: $copied" ;; esac
expect "it has the snapshot's software and settings, and the plugins it was given" "$(echo "$copied" | field "(d['spec']['version'], d['spec']['loader'], [(m['project'], bool(m.get('version'))) for m in d['spec']['mods']], d['spec']['properties']['motd'], d['spec']['resources']['memory'])")" "('1.21.4', 'paper', [('luckperms', True)], 'e2e probe', '2Gi')"
expect "and an address of its own" "$(echo "$copied" | field "(d['spec']['expose']['hostname'], d['spec']['state'])")" "('copy.$ORG.test', 'Running')"
expect "it has the snapshot's files" "$(call "$COPY/files/content?path=/e2e.txt")" "written by e2e"
expect "but the picture it was given, not the one they brought" "$(call "$COPY/icon" | python3 -c 'import hashlib, sys; d = sys.stdin.buffer.read(); print(len(d) > 0 and hashlib.sha1(d).hexdigest() != sys.argv[1])' "$shown")" True
wait_phase Running "$COPY"
# WorldEdit came with the files, and is taken away because the copy was not given it.
expect "and runs on them, with only the plugins it was given" "$(call -d '{"command":"plugins"}' "$COPY/console" | field "('LuckPerms' in d['output'], 'WorldEdit' in d['output'])")" "(True, False)"
expect "players reach it by its own name" "$(python3 "$HERE/mcping.py" "copy.$ORG.test" status "$ROUTER_HOST" "$ROUTER_PORT")" "e2e probe"
expect "the server it was copied from is as it was" "$(call "$SRV" | field "(d['status']['phase'], d['spec']['expose']['hostname'])")" "('Stopped', '$HOST')"
expect "it has no history of its own yet" "$(call "$COPY/snapshots" | field "len(d['snapshots'])")" 0
expect "a server can be deleted with no last snapshot of it" "$(call -o /dev/null -w '%{http_code}' -X DELETE "$COPY?snapshot=false")" 204
# One that can never get its files, being bound for a node that does not exist.
call -d "{\"name\":\"stuck\",\"fromSnapshot\":\"$LAST\",\"spec\":{\"nodeSelector\":{\"avsys.dev/no-such-node\":\"true\"}}}" "$API/orgs/$ORG/servers" >/dev/null
expect "a server still waiting for its files is not started" "$(call -X POST "$API/orgs/$ORG/servers/stuck/start" | field "d['code']")" creating
expect "deleting it calls the copy off" "$(call -o /dev/null -w '%{http_code}' -X DELETE "$API/orgs/$ORG/servers/stuck")" 204

step "duplicating a server"
TWIN=$API/orgs/$ORG/servers/twin
echo "only in the original" | call -X PUT --data-binary @- "$SRV/files/content?path=/twin.txt" >/dev/null
call -d '{"name":"twin","fromServer":"probe","spec":{"state":"Stopped"}}' "$API/orgs/$ORG/servers?wait=true" > "$WORK/twin.json" &
duplicating=$!
# Its picture is asked for while its files are on their way, as a list of
# servers does: it has none yet, and that is not to be remembered.
asked=""
for _ in $(seq 1 600); do
  if [ "$(call -o /dev/null -w '%{http_code}' "$TWIN")" = 200 ]; then
    asked=$(call -o /dev/null -w '%{http_code}' "$TWIN/icon")
    break
  fi
  kill -0 "$duplicating" 2>/dev/null || break
  sleep 0.2
done
wait "$duplicating" || true
twin=$(cat "$WORK/twin.json")
case "$twin" in *'"spec"'*) ;; *) fail "the server was not duplicated: $twin" ;; esac
expect "a copy has the original's software" "$(echo "$twin" | field "(d['spec']['version'], d['spec']['loader'], sorted(m['project'] for m in d['spec']['mods']))")" "('1.21.4', 'paper', ['luckperms', 'worldedit'])"
expect "and its files as they were a moment ago" "$(call "$TWIN/files/content?path=/twin.txt")" "only in the original"
expect "and its world, from where the original's came, copied from it" "$(echo "$twin" | field "(d['spec']['worldOrigin']['kind'], d['spec']['worldOrigin']['server'])")" "('new', 'probe')"
[ "$asked" = 404 ] || echo "note: the copy's picture was not asked for before its files were in (got '$asked')"
expect "and the picture that came with them, though it was asked for before" "$(call "$TWIN/icon" | python3 -c 'import hashlib, sys; print(hashlib.sha1(sys.stdin.buffer.read()).hexdigest())')" "$shown"
copies="len([s for s in d['snapshots'] if s['trigger'] == 'copy'])"
expect "it was made from a snapshot taken for it" "$(call "$SRV/snapshots" | field "$copies")" 1
# A copy that differs from its original in what the request names, and in nothing else.
# Answered at once, before its snapshot: the panel sees the rest through.
second=$(call -d '{"name":"twin-2","fromServer":"probe","picture":null,"spec":{"state":"Stopped","properties":{"difficulty":"peaceful","motd":null},"autoWhitelist":"admin"}}' "$API/orgs/$ORG/servers")
expect "a copy is answered with before its files are in" "$(call "$API/orgs/$ORG/servers/twin-2/operation" | field "d and d['kind']")" create
for _ in $(seq 1 300); do [ "$(call "$API/orgs/$ORG/servers/twin-2/operation")" = null ] && break; sleep 1; done
expect "and is then made" "$(call "$API/orgs/$ORG/servers/twin-2" | field "(d['status'].get('snapshots') or {}).get('error', '')")" ""
expect "a second copy with nothing changed in the original needs no new one" "$(call "$SRV/snapshots" | field "$copies")" 1
expect "a copy takes the settings it is asked to have" "$(echo "$second" | field "(d['spec']['properties'].get('difficulty'), 'motd' in d['spec']['properties'], d['spec']['autoWhitelist'])")" "('peaceful', False, 'admin')"
expect "and no picture, when asked for none" "$(call -o /dev/null -w '%{http_code}' "$API/orgs/$ORG/servers/twin-2/icon")" 404
expect "and the rest from its original" "$(echo "$second" | field "(d['spec']['version'], sorted(m['project'] for m in d['spec']['mods']))")" "('1.21.4', ['luckperms', 'worldedit'])"
expect "the original is as it was" "$(call "$SRV" | field "(d['status']['phase'], d['spec']['expose']['hostname'])")" "('Stopped', '$HOST')"
for name in twin twin-2; do
  call -o /dev/null -X DELETE "$API/orgs/$ORG/servers/$name?snapshot=false"
done
for _ in $(seq 1 30); do
  [ "$(call "$API/orgs/$ORG/servers" | field 'len(d)')" = 1 ] && break
  sleep 2
done
# Removed again, so that what follows counts the snapshots it expects.
copy=$(call "$SRV/snapshots" | field "[s['id'] for s in d['snapshots'] if s['trigger'] == 'copy'][0]")
# Several snapshots go in one request: all of them, or none if one is not there.
expect "deleting several stops at one that is unknown" "$(call -o /dev/null -w '%{http_code}' -X DELETE -d "{\"ids\":[\"$copy\",\"0000000000000000\"]}" "$API/orgs/$ORG/snapshots")" 404
expect "the snapshot it was made from is an ordinary one" "$(call -X DELETE -d "{\"ids\":[\"$copy\"]}" "$API/orgs/$ORG/snapshots" | field "d['deleted']")" 1

fi

if part servers; then

step "templates"
# A server saved as a template, which servers are then made from. Its
# versions are not among the server's snapshots, nor the organization's.
echo "kept in the template" | call -X PUT --data-binary @- "$SRV/files/content?path=/template.txt" >/dev/null
# A datapack in its world, which a server given a new world keeps.
echo "a datapack" | call -X PUT --data-binary @- "$SRV/files/content?path=/world/datapacks/e2e.zip" >/dev/null
tpl=$(call -d '{"name":"E2E Lobby","description":"Made by e2e","server":"probe"}' "$API/orgs/$ORG/templates?wait=true")
TPL=$(echo "$tpl" | field "d['id']") || fail "no template was made: $tpl"
expect "a template is made with its first version" "$(echo "$tpl" | field "(d['name'], len(d['versions']), d['current']['trigger'])")" "('E2E Lobby', 1, 'template')"
expect "another of its name is not" "$(call -d '{"name":"e2e lobby","server":"probe"}' "$API/orgs/$ORG/templates" | field "d['code']")" conflict
expect "it is not among the server's snapshots" "$(call "$SRV/snapshots" | field "[s for s in d['snapshots'] if s['trigger'] == 'template']")" "[]"
expect "nor the organization's" "$(call "$API/orgs/$ORG/snapshots" | field "[s for s in d['snapshots'] if s['trigger'] == 'template']")" "[]"
echo "changed after" | call -X PUT --data-binary @- "$SRV/files/content?path=/template.txt" >/dev/null
again=$(call -d '{"server":"probe"}' "$API/orgs/$ORG/templates/$TPL/versions?wait=true")
expect "the server saved again is its newest version" "$(echo "$again" | field "(len(d['versions']), d['current']['id'] == d['versions'][0]['id'])")" "(2, True)"
FIRST=$(echo "$again" | field "d['versions'][1]['id']")
call -X DELETE "$SRV/files?path=/world/datapacks/e2e.zip" >/dev/null
expect "and its first can be the one used again" "$(call -X PATCH -d "{\"current\":\"$FIRST\"}" "$API/orgs/$ORG/templates/$TPL" | field "d['current']['id']")" "$FIRST"
made=$(call -d "{\"name\":\"from-template\",\"fromTemplate\":\"$TPL\",\"spec\":{\"state\":\"Stopped\",\"expose\":{\"hostname\":\"from-template.$ORG.test\"}}}" "$API/orgs/$ORG/servers?wait=true")
case "$made" in *'"spec"'*) ;; *) fail "no server was made from the template: $made" ;; esac
FROM=$API/orgs/$ORG/servers/from-template
expect "a server made from a template has the files of the version used" "$(call "$FROM/files/content?path=/template.txt")" "kept in the template"
expect "and its software" "$(echo "$made" | field "(d['spec']['loader'], d['spec']['version'])")" "('paper', '1.21.4')"
expect "and its world, by way of the template" "$(echo "$made" | field "(d['spec']['worldOrigin']['kind'], d['spec']['worldOrigin']['template']['id'] == '$TPL')")" "('new', True)"
expect "a template's version is not deleted as a server's snapshot" "$(call -X DELETE "$API/orgs/$ORG/snapshots/$FIRST" | field "d['code']")" template
call -X DELETE "$FROM?snapshot=false" >/dev/null
# One made with a new world has the template's files but not its world,
# whose datapacks stay, nor its seed. A world of one's own then goes in.
fresh=$(call -d "{\"name\":\"fresh-world\",\"fromTemplate\":\"$TPL\",\"world\":\"new\",\"spec\":{\"state\":\"Stopped\",\"expose\":{\"hostname\":\"fresh-world.$ORG.test\"}}}" "$API/orgs/$ORG/servers?wait=true")
case "$fresh" in *'"spec"'*) ;; *) fail "no server was made from the template with a new world: $fresh" ;; esac
FRESH=$API/orgs/$ORG/servers/fresh-world
expect "a new world is said to be new" "$(echo "$fresh" | field "(d['spec']['worldOrigin']['kind'], 'template' in d['spec']['worldOrigin'])")" "('new', False)"
expect "a server made with a new world has the template's files and not its world" "$(call "$FRESH/files/content?path=/template.txt") $(call -o /dev/null -w '%{http_code}' "$FRESH/files/content?path=/world/level.dat")" "kept in the template 404"
expect "but the datapacks that were in it" "$(call "$FRESH/files/content?path=/world/datapacks/e2e.zip")" "a datapack"
expect "and not the old world's seed" "$(call "$FRESH/files/content?path=/server.properties" | grep -c '^level-seed=' || true)" 0
call -X PUT --data-binary "@$WORK/save.tar.gz" "$FRESH/import?root=saves%2FMy%20World&world=true&wait=true" >/dev/null
expect "a world of one's own goes in beside its files" "$(call -o /dev/null -w '%{http_code}' "$FRESH/files/content?path=/world/level.dat") $(call "$FRESH/files/content?path=/world/datapacks/e2e.zip") / $(call "$FRESH/files/content?path=/template.txt")" "200 a datapack / kept in the template"
expect "and with one there, another does not go over it" "$(call -X PUT --data-binary "@$WORK/save.tar.gz" "$FRESH/import?root=saves%2FMy%20World&world=true" | field "d['code']")" has_world
call -X DELETE "$FRESH?snapshot=false" >/dev/null
# Given a world of its own, kept with it: a server made from it has the
# template's files and that world, put in from where the panel keeps it.
expect "a template is given a world of its own" "$(call -X PUT --data-binary "@$WORK/save.tar.gz" "$API/orgs/$ORG/templates/$TPL/world?root=saves%2FMy%20World&name=My%20World" | field "(d['world'], d['ownWorld']['root'])")" "('own', 'saves/My World')"
call -d "{\"name\":\"own-from-template\",\"fromTemplate\":\"$TPL\",\"spec\":{\"state\":\"Stopped\",\"expose\":{\"hostname\":\"own-from-template.$ORG.test\"}}}" "$API/orgs/$ORG/servers?wait=true" >/dev/null
OWNT=$API/orgs/$ORG/servers/own-from-template
expect "a server made from it has its files and not its version's world" "$(call "$OWNT/files/content?path=/template.txt") $(call -o /dev/null -w '%{http_code}' "$OWNT/files/content?path=/world/level.dat")" "kept in the template 404"
call -X PUT "$OWNT/import?world=true&template=$TPL&wait=true" >/dev/null
expect "and is given the template's world" "$(call -o /dev/null -w '%{http_code}' "$OWNT/files/content?path=/world/level.dat") $(call "$OWNT/files/content?path=/world/datapacks/e2e.zip")" "200 a datapack"
expect "which it says came with the template" "$(call "$OWNT" | field "(d['spec']['worldOrigin']['kind'], d['spec']['worldOrigin']['template']['id'] == '$TPL')")" "('template', True)"
call -X DELETE "$OWNT?snapshot=false" >/dev/null
expect "its world is taken away" "$(call -X DELETE "$API/orgs/$ORG/templates/$TPL/world" | field "d.get('world')")" None
# Duplicated from the version used, and made from a snapshot: copies, under
# names of their own, that outlast what they were made from.
copy=$(call -d "{\"name\":\"E2E Lobby copy\",\"snapshot\":\"$FIRST\"}" "$API/orgs/$ORG/templates")
COPY=$(echo "$copy" | field "d['id']") || fail "no template was duplicated: $copy"
expect "a template is duplicated from its version" "$(echo "$copy" | field "(len(d['versions']), d['current']['server'] == 'template-' + d['id'], d['current']['id'] != '$FIRST')")" "(1, True, True)"
PROBE_SNAP=$(call -X POST "$SRV/snapshots?wait=true" | field "d['id']") || fail "no snapshot of the server was taken"
fromsnap=$(call -d "{\"name\":\"E2E From a snapshot\",\"snapshot\":\"$PROBE_SNAP\"}" "$API/orgs/$ORG/templates")
FROMSNAP=$(echo "$fromsnap" | field "d['id']") || fail "no template was made from a snapshot: $fromsnap"
expect "a template is made from a snapshot" "$(echo "$fromsnap" | field "(len(d['versions']), d['current']['trigger'])")" "(1, 'template')"
expect "which is still the server's own" "$(call "$SRV/snapshots" | field "[s['trigger'] for s in d['snapshots'] if s['id'] == '$PROBE_SNAP']")" "['manual']"
expect "a template is deleted, its versions with it" "$(call -o /dev/null -w '%{http_code}' -X DELETE "$API/orgs/$ORG/templates/$TPL")" 204
made=$(call -d "{\"name\":\"from-copy\",\"fromTemplate\":\"$COPY\",\"spec\":{\"state\":\"Stopped\",\"expose\":{\"hostname\":\"from-copy.$ORG.test\"}}}" "$API/orgs/$ORG/servers?wait=true")
case "$made" in *'"spec"'*) ;; *) fail "no server was made from the duplicate: $made" ;; esac
expect "its duplicate still makes servers with its files" "$(call "$API/orgs/$ORG/servers/from-copy/files/content?path=/template.txt")" "kept in the template"
call -X DELETE "$API/orgs/$ORG/servers/from-copy?snapshot=false" >/dev/null
for t in "$COPY" "$FROMSNAP"; do call -X DELETE "$API/orgs/$ORG/templates/$t" >/dev/null; done
# Not part of the server's history that later steps count.
expect "the snapshot a template was made from is deleted on its own" "$(call -o /dev/null -w '%{http_code}' -X DELETE "$API/orgs/$ORG/snapshots/$PROBE_SNAP")" 204
# Made with changes of its own, laid over its version's settings as a copy's
# request would be; a server made from it has them, under what it is given.
changed=$(call -d '{"name":"E2E Changed","server":"probe","changes":{"properties":{"motd":"From the template","difficulty":"peaceful"},"expose":{"type":"Router","hostname":"not-kept.test"}}}' "$API/orgs/$ORG/templates?wait=true")
CHANGED=$(echo "$changed" | field "d['id']") || fail "no template was made with changes: $changed"
expect "a template made with changes has them" "$(call "$API/orgs/$ORG/templates/$CHANGED" | field "(d['spec']['properties']['motd'], d['spec']['properties']['difficulty'], d['spec']['expose'].get('hostname') != 'not-kept.test')")" "('From the template', 'peaceful', True)"
call -X PATCH -d '{"changes":{"properties":{"pvp":"false"}}}' "$API/orgs/$ORG/templates/$CHANGED" >/dev/null
made=$(call -d "{\"name\":\"from-changed\",\"fromTemplate\":\"$CHANGED\",\"spec\":{\"state\":\"Stopped\",\"properties\":{\"difficulty\":\"hard\"},\"expose\":{\"hostname\":\"from-changed.$ORG.test\"}}}" "$API/orgs/$ORG/servers?wait=true")
expect "a server made from it has its changes, under its own" "$(echo "$made" | field "(d['spec']['properties'].get('motd'), d['spec']['properties'].get('pvp'), d['spec']['properties'].get('difficulty'))")" "('From the template', 'false', 'hard')"
call -X DELETE "$API/orgs/$ORG/servers/from-changed?snapshot=false" >/dev/null
call -X DELETE "$API/orgs/$ORG/templates/$CHANGED" >/dev/null
expect "and is gone" "$(call "$API/orgs/$ORG/templates" | field 'len(d)')" 0
# One of settings alone has no server behind it, until one is saved into it.
set=$(call -d '{"name":"E2E Settings","spec":{"loader":"fabric","version":"LATEST","resources":{"memory":"2Gi"},"storage":{"size":"2Gi"},"expose":{"type":"Router","hostname":"not-kept.test"}}}' "$API/orgs/$ORG/templates")
SET=$(echo "$set" | field "d['id']") || fail "no template of settings alone was made: $set"
expect "a template of settings alone is made, without what is a server's own" "$(echo "$set" | field "(d['settingsOnly'], d['spec']['loader'], d['spec']['version'], d['spec']['expose'].get('hostname'))")" "(True, 'fabric', 'LATEST', None)"
expect "no server is copied from it" "$(call -d "{\"name\":\"from-settings\",\"fromTemplate\":\"$SET\"}" "$API/orgs/$ORG/servers" | field "d['code']")" settings_only
expect "a server saved into it gives it a version, which it is made from then" "$(call -d '{"server":"probe"}' "$API/orgs/$ORG/templates/$SET/versions?wait=true" | field "(d['settingsOnly'], len(d['versions']), 'spec' in d)")" "(False, 1, False)"
expect "and it is deleted with that" "$(call -o /dev/null -w '%{http_code}' -X DELETE "$API/orgs/$ORG/templates/$SET")" 204
call -X DELETE "$SRV/files?path=/template.txt" >/dev/null
for _ in $(seq 1 30); do
  [ "$(call "$API/orgs/$ORG/servers" | field 'len(d)')" = 1 ] && break
  sleep 2
done

# Run by itself, what the parts before would have left.
[ "$PART" = servers ] && make_packs

step "a new server given files from this computer"
# As the new-server form does it: made stopped, its files sent straight
# after, before its volume is there, which is waited for; then started.
FRESH=$API/orgs/$ORG/servers/fresh
made=$(call -d '{"name":"fresh","spec":{"eula":true,"loader":"paper","version":"1.21.4","state":"Stopped","resources":{"memory":"2Gi"},"storage":{"size":"2Gi"}}}' "$API/orgs/$ORG/servers")
case "$made" in *'"spec"'*) ;; *) fail "the server was not made: $made" ;; esac
curl -sSfL -o "$WORK/veinminer.zip" "$PACK" || fail "could not fetch the datapack to upload"
sent=$(call -X PUT --data-binary @"$WORK/veinminer.zip" "$FRESH/content?kind=datapack&name=Veinminer-1.2.4.zip&wait=true")
expect "a file sent before its volume is there waits for it, and is listed" "$(echo "$sent" | field "[m['project'] for m in d['spec']['mods'] if m['source'] == 'upload']")" "['Veinminer-1.2.4.zip']"
packed=$(call -X PUT --data-binary @"$WORK/pack.zip" "$FRESH/resource-pack?name=e2e-pack.zip&wait=true")
expect "and so does a resource pack" "$(echo "$packed" | field "d['spec']['resourcePack']['sha1']")" "$PACK_SHA"
# The form gives it several, each on top of the one under, then in the order picked.
stacked=$(call -X POST --data-binary @"$WORK/pack2.zip" "$FRESH/resource-packs?name=two.zip&wait=true")
expect "another goes on top of it before it first starts" "$(echo "$stacked" | field "[p['sha1'] for p in d['spec']['resourcePack']['stack']]")" "['$PACK2_SHA', '$PACK_SHA']"
turned=$(call -X PUT -d '{"order":["'"$PACK_SHA"'","'"$PACK2_SHA"'"]}' "$FRESH/resource-packs?wait=true")
expect "and they are put in another order" "$(echo "$turned" | field "[p['sha1'] for p in d['spec']['resourcePack']['stack']]")" "['$PACK_SHA', '$PACK2_SHA']"
JOINED=$(echo "$turned" | field "d['spec']['resourcePack']['sha1']")
call -X POST "$FRESH/start" >/dev/null
wait_phase Running "$FRESH"
expect "started, the game has the datapack" "$(call -d '{"command":"datapack list enabled"}' "$FRESH/console" | field "d['output']")" "Veinminer-1.2.4.zip"
expect "and offers the pack" "$(call "$FRESH/files/content?path=/server.properties" | python3 -c 'import sys; p = dict(l.split("=", 1) for l in sys.stdin.read().splitlines() if "=" in l and not l.startswith("#")); print(p.get("resource-pack-sha1"))')" "$JOINED"
call -o /dev/null -X DELETE "$FRESH?snapshot=false"
for _ in $(seq 1 30); do
  [ "$(call "$API/orgs/$ORG/servers" | field 'len(d)')" = 1 ] && break
  sleep 2
done

if [ -n "${AVSYS_E2E_CONTAINER_LOG:-}" ]; then
  step "a Fabric server's restart while Fabric's site does not answer"
  # Fabric installed, a restart asked to ask a site that answers nothing
  # for its loader starts with the loader it has, and fetches nothing.
  FAB=$API/orgs/$ORG/servers/fabric
  made=$(call -d '{"name":"fabric","spec":{"eula":true,"loader":"fabric","version":"1.21.4","resources":{"memory":"2Gi"},"storage":{"size":"2Gi"}}}' "$API/orgs/$ORG/servers")
  case "$made" in *'"spec"'*) ;; *) fail "the server was not made: $made" ;; esac
  wait_phase Running "$FAB"
  loader=$(call "$FAB/files/content?path=/.fabric-manifest.json" | field "d['origin']['loader']") || fail "Fabric was not installed"
  set_spec '{"spec":{"env":[{"name":"FABRIC_META_BASE_URL","value":"http://127.0.0.1:9"}]}}' "$FAB"
  act restart "$FAB"
  for _ in $(seq 1 90); do [ "$(phase_now "$FAB")" != Running ] && break; sleep 1; done
  wait_phase Running "$FAB"
  started=$(sh -c "$AVSYS_E2E_CONTAINER_LOG" container-log "$ORG" fabric 2>/dev/null)
  expect "it starts with the loader it has" "$started" "[avsys] 127.0.0.1:9 does not answer: starting with the installed Fabric loader $loader"
  case "$started" in *"'install-fabric-loader' command failed"* | *"Downloading"*"fabric-server-mc"*) fail "and the image asked for Fabric anyway" ;; esac
  expect "and the game runs on it" "$(call -f "$FAB/files/content?path=/logs/latest.log")" "Loading Minecraft 1.21.4 with Fabric Loader $loader"
  game_clean "and its log is clean" "$FAB"
  call -o /dev/null -X DELETE "$FAB?snapshot=false"
  for _ in $(seq 1 30); do
    [ "$(call "$API/orgs/$ORG/servers" | field 'len(d)')" = 1 ] && break
    sleep 2
  done
fi

step "a new server from a .mrpack"
# A Modrinth pack file made here: Fabric on 1.21.4, one mod for the server
# and one for players only, and files of its own for both and for the
# server alone. As the form does it: made stopped, the file sent in parts
# to the organization, then taken as its modpack, then started.
python3 - "$WORK/probe.mrpack" <<'PY'
import json, sys, zipfile
cdn = "https://cdn.modrinth.com/data"
index = {
    "formatVersion": 1, "game": "minecraft", "versionId": "1.0.0", "name": "E2E Pack",
    "files": [
        {"path": "mods/lithium-fabric-0.15.3+mc1.21.4.jar", "env": {"client": "required", "server": "required"},
         "hashes": {"sha1": "b7100505d1178b0f9a1dac4a24472ad1293b890c"}, "fileSize": 797555,
         "downloads": [cdn + "/gvQqBUqZ/versions/u8pHPXJl/lithium-fabric-0.15.3%2Bmc1.21.4.jar"]},
        {"path": "mods/sodium-fabric-0.6.13+mc1.21.4.jar", "env": {"client": "required", "server": "unsupported"},
         "hashes": {"sha1": "c881d2db971207c396b5629632437f1520c0c478"}, "fileSize": 1306799,
         "downloads": [cdn + "/AANobbMI/versions/c3YkZvne/sodium-fabric-0.6.13%2Bmc1.21.4.jar"]},
    ],
    "dependencies": {"minecraft": "1.21.4", "fabric-loader": "0.16.10"},
}
with zipfile.ZipFile(sys.argv[1], "w") as z:
    z.writestr("modrinth.index.json", json.dumps(index))
    z.writestr("overrides/config/e2e.txt", "from the pack\n")
    z.writestr("server-overrides/e2e-server.txt", "for the server\n")
PY
MRPACK_SHA=$(python3 -c 'import hashlib,sys; print(hashlib.sha1(open(sys.argv[1],"rb").read()).hexdigest())' "$WORK/probe.mrpack")
MRPACK_SIZE=$(wc -c <"$WORK/probe.mrpack" | tr -d ' ')
PACKED=$API/orgs/$ORG/servers/packed
made=$(call -d '{"name":"packed","spec":{"eula":true,"state":"Stopped","modpack":{"source":"upload","project":"probe.mrpack","title":"E2E Pack","gameVersion":"1.21.4","loader":"fabric"},"resources":{"memory":"2Gi"},"storage":{"size":"2Gi"}}}' "$API/orgs/$ORG/servers")
case "$made" in *'"spec"'*) ;; *) fail "the server was not made: $made" ;; esac
expect "it is not started before its file is there" "$(call -X POST "$PACKED/start" | field "d['code']")" no_modpack
call -X PUT --data-binary @"$WORK/probe.mrpack" "$API/orgs/$ORG/uploads?upload=e2e-mrpack-upload&offset=0&length=$MRPACK_SIZE&size=$MRPACK_SIZE" >/dev/null
sent=$(call -X PUT "$PACKED/modpack?name=probe.mrpack&upload=e2e-mrpack-upload&size=$MRPACK_SIZE&wait=true")
expect "the file is read, and kept by its SHA-1" "$(echo "$sent" | field "(d['spec']['modpack']['version'], d['spec']['modpack']['title'], d['spec']['modpack']['versionName'], d['spec']['modpack']['loader'], d['spec']['modpack']['gameVersion'])")" "('$MRPACK_SHA', 'E2E Pack', '1.0.0', 'fabric', '1.21.4')"
expect "in the server's files" "$(call -o /dev/null -w '%{http_code}' "$PACKED/files/content?path=/.avsys/content/$MRPACK_SHA.mrpack")" 200
call -X POST "$PACKED/start" >/dev/null
wait_phase Running "$PACKED"
expect "started, it has the pack's mod for the server and not the one for players" "$(call "$PACKED/files?path=/mods" | field "sorted(e['name'] for e in d['entries'])")" "['lithium-fabric-0.15.3+mc1.21.4.jar']"
expect "and the game loaded it" "$(call "$PACKED/files/content?path=/logs/latest.log" | grep -q -- '- lithium ' && echo loaded)" loaded
expect "and the pack's own files" "$(call "$PACKED/files/content?path=/config/e2e.txt") / $(call "$PACKED/files/content?path=/e2e-server.txt")" "from the pack / for the server"

step "a pack's restart while Fabric's site does not answer"
# The image reads an uploaded pack again on every start, puts its own files
# back, and asks Fabric's site for its loader. With that site out of the
# start's reach (a proxy that is not there, which only the start's own
# questions go through), the pack is started with what it has, Fabric
# asking nothing, and its files left as they are.
echo "changed here" | call -X PUT --data-binary @- "$PACKED/files/content?path=/config/e2e.txt" >/dev/null
set_spec '{"spec":{"env":[{"name":"https_proxy","value":"http://127.0.0.1:9"}]}}' "$PACKED"
act restart "$PACKED"
for _ in $(seq 1 90); do [ "$(phase_now "$PACKED")" != Running ] && break; sleep 1; done
wait_phase Running "$PACKED"
if [ -n "${AVSYS_E2E_CONTAINER_LOG:-}" ]; then
  started=$(sh -c "$AVSYS_E2E_CONTAINER_LOG" container-log "$ORG" packed 2>/dev/null)
  expect "it starts with the pack it has" "$started" "[avsys] meta.fabricmc.net does not answer: starting with the installed E2E Pack"
  case "$started" in *"Processing modpack files"* | *"'install-modrinth-modpack' command failed"*) fail "and the image installed the pack anyway" ;; esac
fi
expect "on the pack's loader" "$(call -f "$PACKED/files/content?path=/logs/latest.log")" "Loading Minecraft 1.21.4 with Fabric Loader 0.16.10"
expect "with the pack's mod" "$(call "$PACKED/files/content?path=/logs/latest.log" | grep -q -- '- lithium ' && echo loaded)" loaded
expect "and the files as they were" "$(call "$PACKED/files/content?path=/config/e2e.txt")" "changed here"
game_clean "and its log is clean" "$PACKED"
call -o /dev/null -X DELETE "$PACKED?snapshot=false"
for _ in $(seq 1 30); do
  [ "$(call "$API/orgs/$ORG/servers" | field 'len(d)')" = 1 ] && break
  sleep 2
done

fi

if part history; then

step "snapshots outlive the server"
# Something that is in no snapshot yet. Deleting the server must not lose it.
echo "written just before the end" | call -X PUT --data-binary @- "$SRV/files/content?path=/last.txt" >/dev/null
expect "deleting a server takes a last snapshot of it first" "$(call -o /dev/null -w '%{http_code}' -X DELETE "$SRV")" 204
for _ in $(seq 1 30); do
  [ "$(call "$API/orgs/$ORG/servers" | field 'len(d)')" = 0 ] && break
  sleep 2
done
history=$(call "$API/orgs/$ORG/snapshots")
expect "a deleted server's snapshots are still listed" "$(echo "$history" | field "sorted({s['server'] for s in d['snapshots']}), len(d['snapshots']), d['usage']['bytes'] > 0")" "(['probe'], 6, True)"
expect "an organization with snapshots is not deleted by accident" "$(call -o /dev/null -w '%{http_code}' -X DELETE "$API/orgs/$ORG")" 409
expect "a snapshot can be removed on purpose" "$(call -o /dev/null -w '%{http_code}' -X DELETE "$API/orgs/$ORG/snapshots/$SNAP")" 204
expect "and is then gone" "$(call "$API/orgs/$ORG/snapshots" | field "len(d['snapshots'])")" 5
FINAL=$(call "$API/orgs/$ORG/snapshots" | field "[s['id'] for s in d['snapshots'] if s['trigger'] == 'final'][0]") || fail "there is no final snapshot of the deleted server"

step "a deleted server comes back"
expect "a new server cannot take the name its snapshots are under" "$(call -d '{"name":"probe","spec":{"eula":true,"loader":"paper","version":"1.21.4"}}' "$API/orgs/$ORG/servers" | field "d['code']")" name_has_history
back=$(call -d "{\"name\":\"probe\",\"fromSnapshot\":\"$FINAL\",\"spec\":{\"state\":\"Stopped\",\"expose\":{\"hostname\":\"$HOST\"}}}" "$API/orgs/$ORG/servers?wait=true")
case "$back" in *'"spec"'*) ;; *) fail "the deleted server was not brought back: $back" ;; esac
expect "under its own name, left stopped as asked" "$(echo "$back" | field "(d['name'], d['spec']['state'], d['spec']['expose']['hostname'])")" "('probe', 'Stopped', '$HOST')"
expect "with its files" "$(call "$SRV/files/content?path=/e2e.txt")" "written by e2e"
expect "down to what was written just before it was deleted" "$(call "$SRV/files/content?path=/last.txt")" "written just before the end"
expect "and its history" "$(call "$SRV/snapshots" | field "len(d['snapshots'])")" 5
# And again with no pause, while what is left of the one just deleted is still
# being cleared away. Its files must not land in a volume that is on its way out.
call -X DELETE "$SRV" >/dev/null
again=$(call -d "{\"name\":\"probe\",\"fromSnapshot\":\"$FINAL\",\"spec\":{\"expose\":{\"hostname\":\"$HOST\"}}}" "$API/orgs/$ORG/servers?wait=true")
case "$again" in *'"spec"'*) ;; *) fail "the server was not brought back straight after being deleted: $again" ;; esac
wait_phase Running
expect "brought back straight after a delete, it keeps its files once it runs" "$(call "$SRV/files/content?path=/e2e.txt")" "written by e2e"
expect "and its plugins" "$(call -d '{"command":"plugins"}' "$SRV/console" | field "d['output']")" WorldEdit

step "a node that is down"
# A server whose files are on a node that stops answering is made again on
# another node from its newest snapshot, as the same server. Every request
# here has a limit: a panel waiting on that node is what is being tested.
if [ -n "${AVSYS_E2E_DOWN_NODE:-}" ]; then
  DOWN=$AVSYS_E2E_DOWN_NODE
  STRANDED="$API/orgs/$ORG/servers/stranded"
  dcall() { call -m 60 "$@"; }
  # What the panel and the cluster say of the server, for a failure here.
  down_dump() {
    printf '\n--- stranded, as the panel has it\n'
    call -m 20 "$STRANDED" 2>&1 || true
    printf '\n'
    call -m 20 "$STRANDED/placement" 2>&1 || true
    printf '\n'
    if [ -n "${AVSYS_E2E_ON_NODE:-}" ]; then
      sh -c "$AVSYS_E2E_ON_NODE kubectl get nodes" 2>&1 || true
      sh -c "$AVSYS_E2E_ON_NODE kubectl -n mc-$ORG get pods,pvc -o wide" 2>&1 || true
      sh -c "$AVSYS_E2E_ON_NODE kubectl get pv -o wide" 2>&1 || true
      sh -c "$AVSYS_E2E_ON_NODE kubectl -n mc-$ORG get events --sort-by=.lastTimestamp" 2>&1 | tail -30 || true
      sh -c "$AVSYS_E2E_ON_NODE kubectl -n avsys logs deploy/avsys --tail=40" 2>&1 || true
    fi
  }
  down_fail() { down_dump; fail "$1"; }
  dexpect() { case "$2" in *"$3"*) printf 'ok: %s\n' "$1" ;; *) down_fail "$1: expected to find '$3' in: $2" ;; esac; }
  # ready_is STATE: waits, three minutes at most, for the node to say so.
  ready_is() {
    for _ in $(seq 1 60); do
      [ "$(dcall "$API/nodes" | field "[n['ready'] for n in d['nodes'] if n['name'] == '$DOWN']")" = "[$1]" ] && return 0
      sleep 3
    done
    return 1
  }

  UP=$(dcall "$API/nodes?memory=1Gi" | field "next((n['name'] for n in d['nodes'] if n['ready'] and n['name'] != '$DOWN'), '')")
  [ -n "$UP" ] || fail "there is no other node to move a server to"
  made=$(dcall -d "{\"name\":\"stranded\",\"node\":\"$DOWN\",\"spec\":{\"eula\":true,\"loader\":\"vanilla\",\"version\":\"1.21.4\",\"state\":\"Stopped\",\"resources\":{\"memory\":\"1Gi\"},\"storage\":{\"size\":\"1Gi\"}}}" "$API/orgs/$ORG/servers")
  case "$made" in *'"spec"'*) ;; *) fail "a server was not made on $DOWN: $made" ;; esac
  written=
  for _ in $(seq 1 60); do
    echo "in the snapshot" | dcall -f -X PUT --data-binary @- "$STRANDED/files/content?path=/kept.txt" >/dev/null 2>&1 && { written=1; break; }
    sleep 3
  done
  [ -n "$written" ] || down_fail "the files of a server on $DOWN could not be written"
  taken=$(call -m 300 -X POST "$STRANDED/snapshots?wait=true")
  TAKEN=$(echo "$taken" | field "d['id']") || down_fail "no snapshot of it was taken: $taken"
  echo "after the snapshot" | dcall -X PUT --data-binary @- "$STRANDED/files/content?path=/after.txt" >/dev/null
  dexpect "its files are on $DOWN" "$(dcall "$STRANDED/placement" | field "(d.get('node'), d.get('local'), d.get('down', False))")" "('$DOWN', True, False)"
  ADDRESS=$(dcall "$STRANDED" | field "d['spec'].get('expose')")

  sh -c "$AVSYS_E2E_NODE_DOWN"
  ready_is False || down_fail "$DOWN did not go down"
  echo "ok: a node that stops answering is down"
  placement=$(dcall "$STRANDED/placement")
  dexpect "a server on it is offered its newest snapshot" "$(echo "$placement" | field "(d.get('down'), d.get('newest', {}).get('id'))" 2>/dev/null) $placement" "(True, '$TAKEN')"
  dexpect "and is not moved as usual" "$(dcall -X POST -d "{\"node\":\"$UP\"}" "$STRANDED/move" | field "d['code']")" node_down
  moved=$(call -m 600 -X POST -d "{\"node\":\"$UP\",\"fromSnapshot\":\"$TAKEN\"}" "$STRANDED/move?wait=true") || down_fail "moving the server from its snapshot did not end: $moved"
  case "$moved" in *'"code"'*) down_fail "moving the server from its snapshot: $moved" ;; esac
  dexpect "it is moved off it from that snapshot" "$(dcall "$STRANDED" | field "(d['status'].get('node'), d['spec']['state'])")" "('$UP', 'Stopped')"
  dexpect "with the files the snapshot has" "$(dcall "$STRANDED/files/content?path=/kept.txt")" "in the snapshot"
  dexpect "and not those written after it" "$(dcall -o /dev/null -w '%{http_code}' "$STRANDED/files/content?path=/after.txt")" 404
  dexpect "on a volume of its own there" "$(dcall "$STRANDED/placement" | field "(d.get('node'), d.get('local'), d.get('down', False))")" "('$UP', True, False)"
  dexpect "under its own address" "$(dcall "$STRANDED" | field "d['spec'].get('expose')")" "$ADDRESS"

  # Back, the node stops what it ran of the server: nothing of it runs there.
  sh -c "$AVSYS_E2E_NODE_UP"
  ready_is True || down_fail "$DOWN did not come back"
  echo "ok: the node comes back"
  left=unknown
  for _ in $(seq 1 40); do
    left=$(sh -c "$AVSYS_E2E_ON_DOWN_NODE crictl ps -q --label io.kubernetes.pod.namespace=mc-$ORG --label io.kubernetes.pod.name=stranded" 2>&1) && [ -z "$left" ] && break
    sleep 3
  done
  [ -z "$left" ] || down_fail "the server's old pod still runs on $DOWN once it is back: $left"
  echo "ok: once back, nothing of the server runs on $DOWN"
  dexpect "and the server stays where it was moved, with its files" "$(dcall "$STRANDED/placement" | field "d.get('node')") $(dcall "$STRANDED/files/content?path=/kept.txt")" "$UP in the snapshot"
  dcall -X DELETE "$STRANDED?snapshot=false" >/dev/null
else
  echo "skip: taking a node down needs the cluster to say how"
fi

fi

step "how long the panel took"
timings || fail "a read of a list took longer than its budget"
