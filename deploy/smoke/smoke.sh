#!/usr/bin/env bash
# Smoke check of the local environment. Run it after `make up`, with the same
# COMPOSE_PROJECT_NAME, NGINX_PORT and MAILPIT_PORT. It stops, kills, pauses
# and recreates the Go instances of that project, and leaves them running. It
# changes nothing if the environment is not healthy.
# It also disconnects one from the project network. Needs Docker and curl. Not
# part of `make check`.
set -uo pipefail

smoke_dir=$(cd "$(dirname "$0")" && pwd)
compose=(docker compose -f "$smoke_dir/../compose.yaml")
project=${COMPOSE_PROJECT_NAME:-shortener-lab}
port=${NGINX_PORT:-8080}
base="http://127.0.0.1:$port"
echo_name="$project-smoke-echo"
second_echo_name="$project-smoke-echo-2"
holder_name="$project-smoke-holder"
tmp=$(mktemp -d)
failures=0
# Set before the first change, so that cleanup only undoes what was done.
changed=0
disconnected=0

pass() { echo "  ok    $1"; }
fail() { echo "  FAIL  $1"; failures=$((failures + 1)); }
check() { # description, command...
    local what=$1
    shift
    if "$@"; then pass "$what"; else fail "$what"; fi
}

# Starts the instances, creating any that an interrupted run had removed.
# `compose start` would not create it, and would run the migrations again.
restore() { "${compose[@]}" up -d --no-deps --no-build "$@" >/dev/null 2>&1; }

# reconnect CONTAINER: puts app-1 back on the network and resumes it.
reconnect() {
    docker network connect --alias app-1 "${project}_default" "$1" >/dev/null 2>&1
    "${compose[@]}" unpause app-1 >/dev/null 2>&1
}

cleanup() {
    touch "$tmp/stop"
    wait
    if ((changed)); then
        docker rm -f "$echo_name" "$second_echo_name" "$holder_name" >/dev/null 2>&1
        ((disconnected)) && reconnect "$cut_off"
        "${compose[@]}" unpause app-1 app-2 >/dev/null 2>&1
        restore app-1 app-2 || echo "could not restore the instances, run make up"
    fi
    rm -rf "$tmp"
}
trap cleanup EXIT

# request HOST PATH [curl options...]: prints the status, keeps the body.
request() {
    local host=$1 path=$2
    shift 2
    curl -s -o "$tmp/body" -w '%{http_code}' --max-time 15 -H "Host: $host" "$@" "$base$path"
}

container() { "${compose[@]}" ps -a -q "$1"; }
health() { docker inspect -f '{{.State.Health.Status}}' "$(container "$1")" 2>/dev/null; }

# wait_healthy SERVICE: up to 60 s.
wait_healthy() {
    local start=$SECONDS
    while ((SECONDS - start < 60)); do
        [[ $(health "$1") == healthy ]] && return 0
        sleep 1
    done
    return 1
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

# stand_in NAME SERVICE: runs echo.sh under the name of a stopped instance.
stand_in() {
    "${compose[@]}" run -d --no-deps --use-aliases --name "$1" \
        -v "$smoke_dir/echo.sh:/echo.sh:ro" --entrypoint nc "$2" -lk -p 8080 -e /bin/sh /echo.sh >/dev/null 2>&1
}

# both_answer HOST PATH: requests until both stand-ins have answered, which is
# when the group of HOST has both of them.
both_answer() {
    local seen='' start=$SECONDS
    while ((SECONDS - start < 30)); do
        [[ $(request "$1" "$2") == 200 ]] && seen+=$(grep '^Stand-in:' "$tmp/body")$'\n'
        (($(sort -u <<<"$seen" | grep -c .) == 2)) && return 0
        sleep 0.2
    done
    return 1
}

# apart METHOD HOST PATH OTHER_HOST OTHER_PATH: four requests that fail on both
# instances through HOST, while OTHER_HOST is requested without pause, until the
# 1 s that a failed instance is skipped has begun. None of those requests to
# OTHER_HOST may fail. A POST is sent once, and a GET that failed also goes
# through the second pass of HOST.
apart() {
    local method=$1 host=$2 path=$3 other=$4 other_path=$5 failing=() sent=0 failed=0 after=0 n counted
    local kind=${path##*/}
    for name in "$echo_name" "$second_echo_name"; do docker exec "$name" rm -f "/tmp/$kind"; done
    # Past the exclusion that an earlier failure may have left.
    sleep 1.5
    for n in 1 2 3 4; do
        curl -s -o /dev/null -w '%{http_code}\n' --max-time 15 -X "$method" -H "Host: $host" "$base$path" >"$tmp/failing$n" &
        failing+=($!)
    done
    while ((after < 5)); do
        kill -0 "${failing[@]}" 2>/dev/null || after=$((after + 1))
        [[ $(request "$other" "$other_path") == 200 ]] || failed=$((failed + 1))
        sent=$((sent + 1))
        sleep 0.05
    done
    wait "${failing[@]}"
    check "$method $host$path: all 4 got 502" test "$(cat "$tmp"/failing[1-4] | grep -cx 502)" = 4
    counted=0
    for name in "$echo_name" "$second_echo_name"; do
        docker exec "$name" test -s "/tmp/$kind" && counted=$((counted + 1))
    done
    check "  having failed on both instances" test "$counted" = 2
    check "  and no request to $other failed, of $sent: $failed" test "$failed" = 0
}

address() {
    docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$(container "$1")"
}

echo "Project $project, $base"

# Its own helpers, left by an interrupted run: Docker may still be creating one
# while the cleanup removes it. Compose counts them as app-1 or app-2, so they
# go before anything looks at those.
docker rm -f "$echo_name" "$second_echo_name" "$holder_name" >/dev/null 2>&1

echo "== AC-OPS-10: every service is up"
for service in nginx app-1 app-2 postgres redis-cache redis-state mailpit; do
    check "$service is healthy" test "$(health "$service")" = healthy
done
check "NGINX publishes port $port" test "$("${compose[@]}" port nginx 80 2>/dev/null)" = "127.0.0.1:$port"

echo "== AC-OPS-09 (partial): one migration step, which the instances wait for"
migrate_id=$(container migrate)
check "exactly one migration container" test "$(wc -w <<<"$migrate_id")" -eq 1
check "migrations exited 0" test "$(docker inspect -f '{{.State.ExitCode}}' "$migrate_id" 2>/dev/null)" = 0
# Read from the configuration: a container recreated with --no-deps carries no
# record of its dependencies, and `migrate` also runs again on every `make up`.
waits_for_migrations() {
    "${compose[@]}" config 2>/dev/null | awk -v service="  $1:" '
        /^  [^ ]/ { inside = ($0 == service) }
        inside && previous == "      migrate:" && /condition: service_completed_successfully$/ { found = 1 }
        { previous = $0 }
        END { exit !found }'
}
for service in app-1 app-2; do
    check "$service waits for the migrations to succeed" waits_for_migrations "$service"
done

if ((failures > 0)); then
    echo
    echo "the environment of $project is not healthy: nothing was changed. Run make up first."
    exit 1
fi

echo "== Redis settings"
setting() { "${compose[@]}" exec -T "$1" redis-cli config get "$2" | tr -d '\r' | paste -sd=; }
check "redis-cache evicts keys" test "$(setting redis-cache maxmemory-policy)" = maxmemory-policy=allkeys-lru
check "redis-state never evicts" test "$(setting redis-state maxmemory-policy)" = maxmemory-policy=noeviction
check "redis-state uses an append-only file" test "$(setting redis-state appendonly)" = appendonly=yes
check "  synced every second" test "$(setting redis-state appendfsync)" = appendfsync=everysec
check "  without periodic snapshots" test "$(setting redis-state save)" = save=

echo "== Published ports and mounts"
for id in $("${compose[@]}" ps -q); do
    docker inspect -f '{{index .Config.Labels "com.docker.compose.service"}} user={{.Config.User}} privileged={{.HostConfig.Privileged}} network={{.HostConfig.NetworkMode}} ports={{json .HostConfig.PortBindings}}{{range .Mounts}} mount={{.Type}}:{{if eq .Type "volume"}}{{.Name}}{{else}}{{.Source}}{{end}}->{{.Destination}},rw={{.RW}}{{end}}' "$id"
done | sort | tee "$tmp/containers" | sed 's/^/        /'
publishing=$(grep -v 'ports={}' "$tmp/containers" | grep -v 'ports=null' | awk '{print $1}' | xargs)
check "only mailpit and nginx publish ports" test "$publishing" = "mailpit nginx"
check "every published port is on 127.0.0.1" test "$(grep -o '"HostIp":"[^"]*"' "$tmp/containers" | sort -u)" = '"HostIp":"127.0.0.1"'

echo "== Domains"
check "app.localhost/ serves the application" test "$(request app.localhost / -D "$tmp/headers")" = 200
check "  with its root element" grep -q '<div id="root">' "$tmp/body"
cp "$tmp/body" "$tmp/index"
# cached VALUE: the Cache-Control of the last response saved with -D.
cached() { grep -i '^Cache-Control:' "$tmp/headers" | tr -d '\r' | cut -d ' ' -f 2-; }
check "  revalidated on every load" test "$(cached)" = no-cache

echo "== AC-WEB-05: reloading a page of the application"
# /50x.html is a default page of the NGINX image, which the build removes.
for path in /login '/login?from=smoke' /no/such/page /50x.html; do
    check "$path answers 200" test "$(request app.localhost "$path" -D "$tmp/headers")" = 200
    check "  with the application" cmp -s "$tmp/body" "$tmp/index"
    check "  revalidated on every load" test "$(cached)" = no-cache
done

# same_page NAME: the last body is that error page.
same_page() { cmp -s "$tmp/body" "$smoke_dir/../../server/internal/redirect/pages/$1.html"; }

echo "== Assets of the application"
assets=$(grep -oE '/assets/[^"]+\.(js|css)' "$tmp/index")
check "the page loads a script and a stylesheet" test "$(grep -cE '\.(js|css)$' <<<"$assets")" -ge 2
for path in $assets; do
    check "$path answers 200" test "$(request app.localhost "$path" -D "$tmp/headers")" = 200
    check "  cached for long" test "$(cached)" = 'public, max-age=31536000, immutable'
done
for path in /assets/index-gone0000.js /assets/gone/index.css /assets/; do
    check "$path, which does not exist, is 404" test "$(request app.localhost "$path" -D "$tmp/headers")" = 404
    check "  without the application" test "$(grep -c 'id="root"' "$tmp/body")" = 0
    check "  with the page of the design" same_page page-not-found
    check "  and not cached" test "$(cached)" = no-store
done

echo "== The API and the other domain"
check "app.localhost/api reaches Go" test "$(request app.localhost /api/none)" = 404
check "  answered by Go" grep -q '404 page not found' "$tmp/body"
check "s.localhost reaches Go" test "$(request s.localhost /healthz)" = 200
check "  answered by Go" grep -qx ok "$tmp/body"
for host in other.localhost 127.0.0.1; do
    check "Host $host gets 404" test "$(request "$host" /healthz)" = 404
    check "  and neither page nor Go" test "$(grep -cE 'id="root"|^ok$|404 page not found' "$tmp/body")" = 0
    check "  with the page of the design" same_page page-not-found
done

echo "== Error pages"
for path in / /abc/def /no-such-link /metrics /_errors/expired.html; do
    check "s.localhost$path is 404" test "$(request s.localhost "$path")" = 404
    check "  with the page of the design" same_page not-found
done
check "app.localhost/metrics is 404" test "$(request app.localhost /metrics)" = 404
check "  with the page of the design" same_page page-not-found
for host in app.localhost s.localhost other.localhost; do
    check "$host serves the font of the pages" test "$(request "$host" /assets/figtree.woff2 -D "$tmp/headers")" = 200
    check "  as a font" grep -qi '^Content-Type: font/woff2' "$tmp/headers"
done

echo "== AC-OPS-06 (partial): both instances receive traffic"
for service in app-1 app-2; do check "$service receives traffic" receives "$service"; done

echo "== AC-OPS-08 (partial): /metrics is not exposed by NGINX"
no_metrics() { test "$(grep -c '^# HELP' "$tmp/body")" = 0; }
for host in app.localhost s.localhost other.localhost; do
    for path in /metrics /metrics/ /api/metrics '/%6Detrics'; do
        code=$(request "$host" "$path")
        # On app.localhost, /metrics/ is a path of the web application.
        if [[ "$host$path" != app.localhost/metrics/ ]]; then
            check "$host$path is 404, got $code" test "$code" = 404
        fi
        check "$host$path has no metrics" no_metrics
    done
done
for service in app-1 app-2; do
    check "$service serves /metrics on the Compose network" \
        test "$("${compose[@]}" exec -T nginx wget -q -O - "http://$service:9090/metrics" | grep -c '^# HELP http_requests_total')" = 1
done

changed=1

# load NAME METHOD: sends requests one after the other until told to stop.
load() {
    while [[ ! -e "$tmp/stop" ]]; do
        curl -s -o /dev/null -w "$2 %{http_code} %{time_total}\n" --max-time 15 \
            -X "$2" -H 'Host: s.localhost' "$base/healthz" >>"$tmp/load-$1"
    done
}

# lose VERB INSTANCE: stops or kills an instance under load. Go answers GET
# /healthz with 200 and POST /healthz with 405, so anything else is a failed
# request. A GET is retried on the other instance and must not fail. A POST in
# flight is not retried, so its failure is only reported.
lose() {
    local verb=$1 instance=$2 since workers=() total get_failed post_failed slowest
    echo "== AC-OPS-06 (partial): under load, docker compose $verb $instance"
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
    get_failed=$(awk '$1 == "GET" && $2 != 200' "$tmp/load" | wc -l)
    post_failed=$(awk '$1 == "POST" && $2 != 405' "$tmp/load" | wc -l)
    slowest=$(awk '$3 > max {max = $3} END {print max}' "$tmp/load")
    echo "        requests: $total, failed GET: $get_failed, failed POST (accepted): $post_failed, slowest: $slowest s"
    awk '{print $1, $2}' "$tmp/load" | sort | uniq -c | sed 's/^/        method and status:/'
    "${compose[@]}" logs --no-log-prefix --since "$since" nginx >"$tmp/window"
    echo "        requests retried on the other instance: $(grep -cE '"upstream_status":"[0-9]+(, | : )' "$tmp/window")"
    check "no GET failed" test "$get_failed" = 0 -a "$(grep -c '^GET ' "$tmp/load")" -gt 0

    restore "$instance"
    check "$instance gets traffic again after coming back" receives "$instance"
}
lose stop app-1
lose kill app-2

# A paused instance accepts connections and never answers, so NGINX cannot know
# before it sends a request there. Requests go on until the log shows one that
# was retried: with proxy_next_upstream off, that one fails instead.
echo "== AC-OPS-06 (partial): a GET stuck on a paused instance is answered by the other"
since=$(date -u +%Y-%m-%dT%H:%M:%S.%NZ)
"${compose[@]}" pause app-1 >/dev/null 2>&1
retried=0
for _ in $(seq 20); do
    code=$(request s.localhost /healthz)
    [[ $code == 200 ]] || break
    "${compose[@]}" logs --no-log-prefix --since "$since" nginx >"$tmp/window"
    if grep -q '"upstream_status":"504, 200"' "$tmp/window"; then
        retried=1
        break
    fi
    sleep 0.5
done
# The same with a POST, which must stay where it was sent. Sent on purpose: under
# load, a POST rarely times out on an instance that is still in the group.
posted=0
for _ in $(seq 20); do
    request s.localhost /healthz -X POST >/dev/null
    "${compose[@]}" logs --no-log-prefix --since "$since" nginx >"$tmp/window"
    if grep -q '"method":"POST".*"upstream_status":"504' "$tmp/window"; then
        posted=1
        break
    fi
    sleep 0.5
done
"${compose[@]}" unpause app-1 >/dev/null 2>&1
check "every GET got 200, last: $code" test "$code" = 200
check "one was retried after the paused instance timed out" test "$retried" = 1
check "a POST timed out on the paused instance" test "$posted" = 1
check "  and was not sent to the other" \
    test "$(grep -c '"method":"POST".*"upstream_status":"504, ' "$tmp/window")" = 0
check "app-1 receives traffic again" receives app-1

# The same, and now DNS drops the instance while requests are stuck on it, as it
# does when one dies. NGINX alone would not retry then: the second pass does.
echo "== AC-OPS-06 (partial): an instance leaves DNS with requests stuck on it"
since=$(date -u +%Y-%m-%dT%H:%M:%S.%NZ)
# Both paused while the requests are sent: the requests stuck on an instance
# count as open, so only two instances that both hang share them. Were app-2
# answering, least_conn could give it nearly all of them.
"${compose[@]}" pause app-1 app-2 >/dev/null 2>&1
stuck=()
# One method at a time, so that each is spread over both instances. Interleaved,
# every GET can land on one and every POST on the other.
for method in GET POST; do
    for n in 1 2 3 4; do
        # On app.localhost the read timeout is long enough for DNS to change.
        curl -s -o /dev/null -w "$method %{http_code}\n" --max-time 45 -X "$method" \
            -H 'Host: app.localhost' "$base/api/none" >"$tmp/stuck-$method$n" &
        stuck+=($!)
    done
    sleep 0.2
done
sleep 1
cut_off=$(container app-1)
disconnected=1
docker network disconnect "${project}_default" "$cut_off" >/dev/null 2>&1
"${compose[@]}" unpause app-2 >/dev/null 2>&1
wait "${stuck[@]}"
cat "$tmp"/stuck-* >"$tmp/stuck"
"${compose[@]}" logs --no-log-prefix --since "$since" nginx >"$tmp/window"
check "every GET was answered by Go" test "$(grep -c '^GET 404' "$tmp/stuck")" = 4
check "one needed the second pass" grep -q '"method":"GET".*"upstream_status":"504 : 404"' "$tmp/window"
check "a POST stuck there got 502" grep -q '^POST 502' "$tmp/stuck"
# Put back the way it left. A new container could get the same address, where
# NGINX still holds connections that were never closed, and would use them up
# one by one first.
reconnect "$cut_off"
disconnected=0
check "app-1 receives traffic again" receives app-1

echo "== AC-OPS-06 (partial): a recreated instance, with a new address"
old=$(address app-1)
"${compose[@]}" rm --stop --force app-1 >/dev/null 2>&1
echo "        app-1 removed"
# Takes the address app-1 had, so that the new container gets another one.
"${compose[@]}" run -d --no-deps --name "$holder_name" --entrypoint sleep app-2 120 >/dev/null 2>&1
restore app-1
check "app-1 has a new address" test "$(address app-1)" != "$old"
check "app-1 gets traffic again after being recreated" receives app-1
docker rm -f "$holder_name" >/dev/null

echo "== AC-EVT-03 (partial): forged client headers do not reach Go"
forged=()
for name in X-Real-IP X-Forwarded-For Forwarded True-Client-IP X-Client-IP CF-Connecting-IP \
    X-Forwarded-Host X-Forwarded-Port X-Forwarded-Server X-Forwarded-Proto \
    X-Cluster-Client-IP Fastly-Client-IP X-Originating-IP Client-IP; do
    forged+=(-H "$name: 203.0.113.9")
done
"${compose[@]}" stop app-1 app-2 >/dev/null 2>&1
# With no instance at all: an upstream failure, for the log check below.
code=$(request s.localhost /healthz)
check "with both instances stopped the answer is 502 or 504, got $code" grep -qE '^50[24]$' <<<"$code"
check "  with the page of the design" same_page unavailable
stand_in "$echo_name" app-1
for _ in $(seq 30); do
    [[ $(request app.localhost /api/echo) == 200 ]] && break
    sleep 1
done
header() { grep -i "^$1:" "$tmp/body" | cut -d ' ' -f 2-; }
for host in app.localhost s.localhost; do
    check "$host: echo answers" test "$(request "$host:$port" /api/echo "${forged[@]}")" = 200
    check "$host: no forged value arrives" test "$(grep -c '203\.0\.113\.' "$tmp/body")" = 0
    check "$host: X-Real-IP is one address" grep -qE '^[0-9.]+$' <<<"$(header X-Real-IP)"
    check "$host: X-Forwarded-For is the same address" test "$(header X-Forwarded-For)" = "$(header X-Real-IP)"
    check "$host: Host keeps the port" test "$(header Host)" = "$host:$port"
    check "$host: X-Forwarded-Host is the same" test "$(header X-Forwarded-Host)" = "$host:$port"
done
# An absolute request target names the host, and the Host header is ignored.
check "absolute target: echo answers" test "$(request other.localhost /echo --request-target http://s.localhost/echo)" = 200
check "absolute target: the Host header does not reach Go" test "$(grep -c 'other\.localhost' "$tmp/body")" = 0
# Inside the NGINX container the right address is known.
"${compose[@]}" exec -T nginx wget -q -O - --header 'Host: s.localhost' \
    --header 'X-Real-IP: 203.0.113.1' --header 'X-Forwarded-For: 203.0.113.2' \
    http://127.0.0.1/echo >"$tmp/body"
check "from 127.0.0.1: X-Real-IP is 127.0.0.1" test "$(header X-Real-IP)" = 127.0.0.1
check "from 127.0.0.1: X-Forwarded-For is 127.0.0.1" test "$(header X-Forwarded-For)" = 127.0.0.1

# A stand-in in place of each instance, so that a route of one domain can fail
# while the other is served. Over the time limit, then no answer at all, and the
# same from the other side.
echo "== AC-OPS-06, AC-DSH-06: a failure on one domain takes no instance from the other"
stand_in "$second_echo_name" app-2
check "app.localhost reaches both stand-ins" both_answer app.localhost /api/echo
check "s.localhost reaches both stand-ins" both_answer s.localhost /echo
apart POST app.localhost /api/slow s.localhost /echo
apart POST app.localhost /api/drop s.localhost /echo
apart POST s.localhost /slow app.localhost /api/echo
# Without the time limit, which a GET would wait for up to three times.
apart GET app.localhost /api/drop s.localhost /echo
apart GET s.localhost /drop app.localhost /api/echo
docker rm -f "$echo_name" "$second_echo_name" >/dev/null
restore app-1 app-2
for service in app-1 app-2; do check "$service receives traffic again" receives "$service"; done
# So that the check can be run again right away.
for service in app-1 app-2 nginx; do check "$service is healthy again" wait_healthy "$service"; done

"${compose[@]}" logs --no-log-prefix nginx >"$tmp/nginx.log" 2>&1

# Over every request of this run, and any before it. In the log, ":" separates
# the first pass from the second one, and an attempt whose connect time is "-"
# never connected, so nothing was sent on it. A second attempt after such a
# failed connection is allowed.
echo "== AC-OPS-06 (partial): no POST is sent again"
grep '"method":"POST"' "$tmp/nginx.log" >"$tmp/posts"
echo "        POST requests in the log: $(wc -l <"$tmp/posts")"
check "there are POST requests to look at" test -s "$tmp/posts"
check "no POST went to an instance in the second pass" \
    test "$(grep -c '"upstream_status":"[^"]* : ' "$tmp/posts")" = 0
delivered_twice=$(awk -F'"upstream_connect_time":"' '{
    split($2, value, "\"")
    attempts = split(value[1], times, /, | : /)
    sent = 0
    for (i = 1; i <= attempts; i++) if (times[i] != "-" && times[i] != "") sent++
    if (sent > 1) twice++
} END { print twice + 0 }' "$tmp/posts")
check "no POST reached an instance more than once" test "$delivered_twice" = 0

echo "== No client addresses in the NGINX logs"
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
