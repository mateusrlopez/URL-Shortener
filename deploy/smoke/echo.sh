#!/bin/sh
# Stands in for an instance during the smoke check: answers each request with
# the request line and headers it received.
cr=$(printf '\r')
received=''
while IFS= read -r line; do
    line=${line%"$cr"}
    [ -z "$line" ] && break
    received="$received$line
"
done
printf 'HTTP/1.1 200 OK\r\nContent-Length: %s\r\nConnection: close\r\n\r\n%s' "${#received}" "$received"
