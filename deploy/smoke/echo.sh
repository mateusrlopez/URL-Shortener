#!/bin/sh
# Stands in for an instance during the smoke check: answers each request with
# the request line and headers it received, and its own host name. A path ending
# in /slow gets no answer in time, and one ending in /drop none at all. Both are
# counted in a file.
cr=$(printf '\r')
received=''
while IFS= read -r line; do
    line=${line%"$cr"}
    [ -z "$line" ] && break
    received="$received$line
"
done
case ${received%%"
"*} in
*'/slow HTTP/'*)
    echo >>/tmp/slow
    exec sleep 15
    ;;
*'/drop HTTP/'*)
    echo >>/tmp/drop
    exit 0
    ;;
esac
received="${received}Stand-in: $(hostname)
"
printf 'HTTP/1.1 200 OK\r\nContent-Length: %s\r\nConnection: close\r\n\r\n%s' "${#received}" "$received"
