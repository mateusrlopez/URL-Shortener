#!/usr/bin/env bash
# Smoke check of the local environment. Run it after `make up`, with the same
# COMPOSE_PROJECT_NAME, NGINX_PORT and MAILPIT_PORT. It stops, kills and
# recreates the Go instances of that project, and leaves them running.
# Needs Docker and curl. Not part of `make check`.
#
# Criteria: AC-OPS-10, AC-OPS-09 (partial), AC-OPS-08 (NGINX does not expose
# /metrics).
set -uo pipefail

smoke_dir=$(cd "$(dirname "$0")" && pwd)
compose=(docker compose -f "$smoke_dir/../compose.yaml")
project=${COMPOSE_PROJECT_NAME:-shortener-lab}
base="http://127.0.0.1:${NGINX_PORT:-8080}"
echo_name="$project-smoke-echo"
holder_name="$project-smoke-holder"
tmp=$(mktemp -d)
failures=0

pass() { echo "  ok    $1"; }
fail() { echo "  FAIL  $1"; failures=$((failures + 1)); }
check() { # description, command...
    local what=$1
    shift
    if "$@"; then pass "$what"; else fail "$what"; fi
}

cleanup() {
    touch "$tmp/stop"
    wait
    docker rm -f "$echo_name" "$holder_name" >/dev/null 2>&1
    "${compose[@]}" start app-1 app-2 >/dev/null 2>&1
    rm -rf "$tmp"
}
trap cleanup EXIT

# request HOST PATH [curl options...]: prints the status, keeps the body.
request() {
    local host=$1 path=$2
    shift 2
    curl -s -o "$tmp/body" -w '%{http_code}' --max-time 10 -H "Host: $host" "$@" "$base$path"
}

# handled INSTANCE: /healthz requests the instance counted, read from a
# container on the Compose network.
handled() {
    "${compose[@]}" exec -T nginx wget -q -O - "http://$1:9090/metrics" 2>/dev/null |
        awk '/^http_requests_total\{.*route="\/healthz"/ {sum += $2} END {print sum + 0}'
}

# receives INSTANCE: sends requests until the instance's counter grows.
receives() {
    local instance=$1 start=$SECONDS before after
    while ((SECONDS - start < 30)); do
        before=$(handled "$instance")
        for _ in 1 2 3 4 5 6; do request s.localhost /healthz >/dev/null; done
        after=$(handled "$instance")
        if ((after > before)); then
            echo "        $instance got traffic after $((SECONDS - start)) s"
            return 0
        fi
        sleep 1
    done
    return 1
}

address() {
    docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$("${compose[@]}" ps -q "$1")"
}

echo "== AC-OPS-10: every service is up"
for service in nginx app-1 app-2 postgres redis-cache redis-state mailpit; do
    health=$(docker inspect -f '{{.State.Health.Status}}' "$("${compose[@]}" ps -q "$service")" 2>/dev/null)
    check "$service is healthy" test "$health" = healthy
done

echo "== AC-OPS-09: one migration step, finished before the instances started"
migrate_id=$("${compose[@]}" ps -a -q migrate)
check "exactly one migration container" test "$(wc -w <<<"$migrate_id")" -eq 1
check "migrations exited 0" test "$(docker inspect -f '{{.State.ExitCode}}' "$migrate_id")" = 0
migrated_at=$(docker inspect -f '{{.State.FinishedAt}}' "$migrate_id")
for service in app-1 app-2; do
    started_at=$(docker inspect -f '{{.State.StartedAt}}' "$("${compose[@]}" ps -q "$service")")
    check "$service started after the migrations" test "$(date -d "$started_at" +%s%N)" -gt "$(date -d "$migrated_at" +%s%N)"
done

echo "== Redis policies"
policy() { "${compose[@]}" exec -T "$1" redis-cli config get maxmemory-policy | tail -n 1 | tr -d '\r'; }
check "redis-cache evicts keys" test "$(policy redis-cache)" = allkeys-lru
check "redis-state never evicts" test "$(policy redis-state)" = noeviction

echo "== Published ports and mounts"
for id in $("${compose[@]}" ps -q); do
    docker inspect -f '{{index .Config.Labels "com.docker.compose.service"}} user={{.Config.User}} privileged={{.HostConfig.Privileged}} network={{.HostConfig.NetworkMode}} ports={{json .HostConfig.PortBindings}}{{range .Mounts}} mount={{.Type}}:{{if eq .Type "volume"}}{{.Name}}{{else}}{{.Source}}{{end}}->{{.Destination}},rw={{.RW}}{{end}}' "$id"
done | sort | tee "$tmp/containers" | sed 's/^/        /'
publishing=$(grep -v 'ports={}' "$tmp/containers" | grep -v 'ports=null' | awk '{print $1}' | xargs)
check "only mailpit and nginx publish ports" test "$publishing" = "mailpit nginx"
check "every published port is on 127.0.0.1" test "$(grep -o '"HostIp":"[^"]*"' "$tmp/containers" | sort -u)" = '"HostIp":"127.0.0.1"'

echo "== Domains"
check "app.localhost/ serves the page" test "$(request app.localhost /)" = 200
check "  with the placeholder" grep -q 'Placeholder page' "$tmp/body"
check "app.localhost/api reaches Go" test "$(request app.localhost /api/none)" = 404
check "  answered by Go" grep -q '404 page not found' "$tmp/body"
check "s.localhost reaches Go" test "$(request s.localhost /healthz)" = 200
check "  answered by Go" grep -qx ok "$tmp/body"
for host in other.localhost 127.0.0.1; do
    check "Host $host gets 404" test "$(request "$host" /healthz)" = 404
    check "  and neither page nor Go" test "$(grep -cE 'Placeholder|^ok$|404 page not found' "$tmp/body")" = 0
done

echo "== Both instances receive traffic"
for service in app-1 app-2; do check "$service receives traffic" receives "$service"; done

echo "== AC-OPS-08: /metrics is not exposed by NGINX"
for host in app.localhost s.localhost; do
    for path in /metrics /api/metrics '/%6Detrics'; do
        code=$(request "$host" "$path")
        check "$host$path is 404, got $code" test "$code" = 404
        check "  without metrics" test "$(grep -c '^# HELP' "$tmp/body")" = 0
    done
done
for service in app-1 app-2; do
    check "$service serves /metrics on the Compose network" \
        test "$("${compose[@]}" exec -T nginx wget -q -O - "http://$service:9090/metrics" | grep -c '^# HELP http_requests_total')" = 1
done

# load NAME METHOD: sends requests one after the other until told to stop.
load() {
    while [[ ! -e "$tmp/stop" ]]; do
        curl -s -o /dev/null -w "$2 %{http_code} %{time_total}\n" --max-time 10 \
            -X "$2" -H 'Host: s.localhost' "$base/healthz" >>"$tmp/load-$1"
    done
}

# lose VERB INSTANCE: stops or kills an instance under load and reports.
# Go answers GET /healthz with 200 and POST /healthz with 405, so anything else
# is a failed request.
lose() {
    local verb=$1 instance=$2 since workers=() total failed slowest
    echo "== Under load: docker compose $verb $instance"
    rm -f "$tmp/stop" "$tmp"/load-*
    since=$(date -u +%Y-%m-%dT%H:%M:%S.%NZ)
    for n in 1 2 3 4; do
        load "get$n" GET &
        workers+=($!)
        load "post$n" POST &
        workers+=($!)
    done
    sleep 3
    "${compose[@]}" "$verb" "$instance" >/dev/null 2>&1
    sleep 8
    touch "$tmp/stop"
    wait "${workers[@]}"

    cat "$tmp"/load-* >"$tmp/load"
    total=$(wc -l <"$tmp/load")
    failed=$(awk '!($1 == "GET" && $2 == 200) && !($1 == "POST" && $2 == 405)' "$tmp/load" | wc -l)
    slowest=$(awk '$3 > max {max = $3} END {print max}' "$tmp/load")
    echo "        requests: $total, failed: $failed, slowest: $slowest s"
    awk '{print $1, $2}' "$tmp/load" | sort | uniq -c | sed 's/^/        method and status:/'
    "${compose[@]}" logs --no-log-prefix --since "$since" nginx >"$tmp/window"
    echo "        requests retried on the other instance: $(grep -c '"upstream_status":"[0-9]*, ' "$tmp/window")"
    echo "        requests over 0.9 s: $(awk '$3 > 0.9' "$tmp/load" | wc -l)"

    "${compose[@]}" start "$instance" >/dev/null 2>&1
    check "$instance gets traffic again after start" receives "$instance"
}
lose stop app-1
lose kill app-2

echo "== A recreated instance, with a new address"
old=$(address app-1)
"${compose[@]}" rm --stop --force app-1 >/dev/null 2>&1
# Takes the address app-1 had, so that the new container gets another one.
"${compose[@]}" run -d --no-deps --name "$holder_name" --entrypoint sleep app-2 120 >/dev/null 2>&1
"${compose[@]}" up -d --no-deps --no-build app-1 >/dev/null 2>&1
check "app-1 has a new address" test "$(address app-1)" != "$old"
check "app-1 gets traffic again after being recreated" receives app-1
docker rm -f "$holder_name" >/dev/null

echo "== Forged client IP headers"
forged=(-H 'X-Real-IP: 203.0.113.1' -H 'X-Forwarded-For: 203.0.113.2, 203.0.113.3'
    -H 'Forwarded: for=203.0.113.4' -H 'True-Client-IP: 203.0.113.5'
    -H 'X-Client-IP: 203.0.113.6' -H 'CF-Connecting-IP: 203.0.113.7')
"${compose[@]}" stop app-1 app-2 >/dev/null 2>&1
# With no instance at all: an upstream failure, for the log check below.
code=$(request s.localhost /healthz)
check "with both instances stopped the answer is 502 or 504, got $code" grep -qE '^50[24]$' <<<"$code"
"${compose[@]}" run -d --no-deps --use-aliases --name "$echo_name" \
    -v "$smoke_dir/echo.sh:/echo.sh:ro" --entrypoint nc app-1 -lk -p 8080 -e /bin/sh /echo.sh >/dev/null 2>&1
for _ in $(seq 30); do
    [[ $(request app.localhost /api/echo) == 200 ]] && break
    sleep 1
done
header() { grep -i "^$1:" "$tmp/body" | cut -d ' ' -f 2-; }
for host in app.localhost s.localhost; do
    check "$host: echo answers" test "$(request "$host" /api/echo "${forged[@]}")" = 200
    check "$host: no forged value arrives" test "$(grep -c '203\.0\.113\.' "$tmp/body")" = 0
    check "$host: X-Real-IP is one address" grep -qE '^[0-9.]+$' <<<"$(header X-Real-IP)"
    check "$host: X-Forwarded-For is the same address" test "$(header X-Forwarded-For)" = "$(header X-Real-IP)"
done
# Inside the NGINX container the right address is known.
"${compose[@]}" exec -T nginx wget -q -O - --header 'Host: s.localhost' \
    --header 'X-Real-IP: 203.0.113.1' --header 'X-Forwarded-For: 203.0.113.2' \
    http://127.0.0.1/echo >"$tmp/body"
check "from 127.0.0.1: X-Real-IP is 127.0.0.1" test "$(header X-Real-IP)" = 127.0.0.1
check "from 127.0.0.1: X-Forwarded-For is 127.0.0.1" test "$(header X-Forwarded-For)" = 127.0.0.1
docker rm -f "$echo_name" >/dev/null
"${compose[@]}" start app-1 app-2 >/dev/null 2>&1
for service in app-1 app-2; do check "$service receives traffic again" receives "$service"; done

echo "== No addresses in the NGINX logs"
"${compose[@]}" logs --no-log-prefix nginx >"$tmp/nginx.log" 2>&1
echo "        lines: $(wc -l <"$tmp/nginx.log")"
check "the log includes upstream failures" grep -qE '"status":50[24]' "$tmp/nginx.log"
check "no IPv4 address" test "$(grep -cE '([0-9]{1,3}\.){3}[0-9]{1,3}' "$tmp/nginx.log")" = 0
check "no IPv6 address" test "$(grep -cE '::|([0-9a-fA-F]{1,4}:){4}' "$tmp/nginx.log")" = 0

echo
if ((failures > 0)); then
    echo "$failures check(s) failed"
    exit 1
fi
echo "all checks passed"
