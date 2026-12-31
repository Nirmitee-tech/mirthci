#!/bin/sh
# Starts the two engines the integration tests use. The tests reset these
# engines, so they are for tests only. The images are pinned by digest.
set -eu
OIE="openintegrationengine/engine@sha256:90f507dd5375979209e53ba2a4d7121ccd6b4f6ddd48332dccfdce303fd0f5d1"   # 4.5.2-ubuntu-jre, amd64 only
MC="nextgenhealthcare/connect@sha256:3c39d537d0b253d99d1c56d4a6d099f0e958e2e40eb6e2076a0bc4ff70338889"       # 4.5.2

start() { # name port image [platform]
  if docker ps -a --format '{{.Names}}' | grep -qx "$1"; then
    docker start "$1" >/dev/null
  else
    docker run -d ${4:+--platform "$4"} --name "$1" -p "$2:8443" "$3" >/dev/null
  fi
}
start mirthci-test-oie 18443 "$OIE" linux/amd64
start mirthci-test-mc 28443 "$MC"

for port in 18443 28443; do
  i=0
  until [ "$(curl -sk -o /dev/null -w '%{http_code}' -H 'X-Requested-With: mirthci' "https://localhost:$port/api/server/version")" = "200" ]; do
    i=$((i + 1))
    [ "$i" -gt 100 ] && { echo "the engine on port $port did not start" >&2; exit 1; }
    sleep 3
  done
  echo "engine on port $port is ready"
done
